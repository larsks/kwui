package main

import (
	"fmt"
	"log/slog"
	"sort"
	"strconv"

	"github.com/adrg/sysfont"
	"github.com/larsks/kwctl/pkg/radio/types"
	"github.com/veandco/go-sdl2/sdl"
	"github.com/veandco/go-sdl2/ttf"
)

// resolveFontPath resolves a font name to a file path using fontconfig
// It tries the requested font first, then falls back to the provided alternatives
func resolveFontPath(fontName string, fallbacks []string, logger *slog.Logger) (string, error) {
	finder := sysfont.NewFinder(nil)

	// Try the requested font first
	font := finder.Match(fontName)
	if font != nil && font.Filename != "" {
		logger.Info("resolved font", "requested", fontName, "path", font.Filename)
		return font.Filename, nil
	}

	// Try fallback fonts
	for _, fallback := range fallbacks {
		font = finder.Match(fallback)
		if font != nil && font.Filename != "" {
			logger.Warn("using fallback font", "requested", fontName, "fallback", fallback, "path", font.Filename)
			return font.Filename, nil
		}
	}

	return "", fmt.Errorf("could not resolve font: %s (tried %d fallbacks)", fontName, len(fallbacks))
}

// formatFrequency formats a frequency string to 3 decimal places
func (a *App) formatFrequency(freqStr string) string {
	freq, err := strconv.ParseFloat(freqStr, 64)
	if err != nil {
		// If parsing fails, return the original string
		return freqStr
	}
	return fmt.Sprintf("%.3f", freq)
}

// PromptState holds the state for the frequency/channel prompt dialog
type PromptState struct {
	input  string // Frequency or channel input
	field  int    // Current focused field (0=freq/channel, 1=shift, 2=txtone, 3=rxtone)
	shift  int    // Selected shift: 0=simplex, 1=up, 2=down
	txTone int    // Selected TX tone index (-1=None, 0-41=tone from ToneValues)
	rxTone int    // Selected RX tone index (-1=None, 0-41=tone from ToneValues)
	error  string // Error message to display (empty if no error)
}

// getToneKeys returns sorted tone keys from the ToneValues map
var toneKeys []int

func initToneKeys() {
	if len(toneKeys) > 0 {
		return
	}
	for k := range types.ToneValues {
		toneKeys = append(toneKeys, k)
	}
	sort.Ints(toneKeys)
}

// getToneDisplay returns the display string for a tone index (-1 for None)
func getToneDisplay(toneIdx int) string {
	if toneIdx == -1 {
		return "None"
	}
	initToneKeys()
	if toneIdx >= 0 && toneIdx < len(toneKeys) {
		key := toneKeys[toneIdx]
		return types.ToneValues[key] + " Hz"
	}
	return "None"
}

// getToneValue returns the tone value string for kwctl (empty for None)
func getToneValue(toneIdx int) string {
	if toneIdx == -1 {
		return ""
	}
	initToneKeys()
	if toneIdx >= 0 && toneIdx < len(toneKeys) {
		key := toneKeys[toneIdx]
		return types.ToneValues[key]
	}
	return ""
}

// getToneIndex returns the tone index for a given tone value string (-1 if not found or empty)
func getToneIndex(toneValue string) int {
	if toneValue == "" || toneValue == "0.0" {
		return -1
	}
	initToneKeys()
	for idx, key := range toneKeys {
		if types.ToneValues[key] == toneValue {
			return idx
		}
	}
	return -1
}

// getShiftIndex returns the shift index for a given shift string
func getShiftIndex(shift string) int {
	switch shift {
	case "up":
		return 1
	case "down":
		return 2
	default:
		return 0 // simplex
	}
}

// App represents the main application
type App struct {
	renderer    *sdl.Renderer
	model       *AppModel
	fontLarge   *ttf.Font
	fontMedium  *ttf.Font
	fontSmall   *ttf.Font
	running     bool
	logger      *slog.Logger
	showHelp    bool
	promptState *PromptState // nil when not showing prompt
}

// NewApp creates a new application instance
func NewApp(renderer *sdl.Renderer, kwctlCmd string, logger *slog.Logger) *App {
	return &App{
		renderer: renderer,
		model:    NewAppModel(kwctlCmd, logger),
		running:  true,
		logger:   logger,
	}
}

// Init initializes the application
func (a *App) Init() error {
	if err := ttf.Init(); err != nil {
		return fmt.Errorf("failed to initialize TTF: %w", err)
	}

	// Use fontconfig to resolve the font name to a file path
	fontPath, err := resolveFontPath(
		"DejaVu Sans Mono",
		[]string{
			"Liberation Mono", // Common on RHEL/Fedora/CentOS
			"FreeMono",        // GNU FreeFont alternative
			"Courier New",     // Windows fallback
			"Courier",         // macOS fallback
			"monospace",       // Generic monospace alias
		},
		a.logger,
	)
	if err != nil {
		return fmt.Errorf("failed to find monospace font: %w", err)
	}

	a.logger.Info("using font", "path", fontPath)

	a.fontLarge, err = ttf.OpenFont(fontPath, 72)
	if err != nil {
		return fmt.Errorf("failed to load large font: %w", err)
	}

	a.fontMedium, err = ttf.OpenFont(fontPath, 24)
	if err != nil {
		return fmt.Errorf("failed to load medium font: %w", err)
	}

	a.fontSmall, err = ttf.OpenFont(fontPath, 16)
	if err != nil {
		return fmt.Errorf("failed to load small font: %w", err)
	}

	// Start background status polling (non-blocking)
	a.model.StartPolling()

	return nil
}

// Cleanup releases application resources
func (a *App) Cleanup() {
	if a.fontLarge != nil {
		a.fontLarge.Close()
	}
	if a.fontMedium != nil {
		a.fontMedium.Close()
	}
	if a.fontSmall != nil {
		a.fontSmall.Close()
	}
	if a.model != nil {
		a.model.Cleanup()
	}
	ttf.Quit()
}

// Run starts the main application loop
func (a *App) Run() {
	for a.running {
		a.handleEvents()

		// Check for status updates (non-blocking)
		select {
		case update := <-a.model.statusChan:
			a.model.HandleStatusUpdate(update)
		default:
		}

		a.render()
		sdl.Delay(16) // ~60 FPS
	}
}

// handleEvents processes SDL events
func (a *App) handleEvents() {
	for event := sdl.PollEvent(); event != nil; event = sdl.PollEvent() {
		switch e := event.(type) {
		case *sdl.QuitEvent:
			a.running = false
		case *sdl.KeyboardEvent:
			if e.Type == sdl.KEYDOWN {
				a.handleKeyPress(e.Keysym)
			}
		}
	}
}

// handleKeyPress handles keyboard input
func (a *App) handleKeyPress(keysym sdl.Keysym) {
	// If help is showing, any key dismisses it without executing commands
	if a.showHelp {
		a.showHelp = false
		return
	}

	// If prompt is showing, route to prompt handler
	if a.promptState != nil {
		a.handlePromptKeyPress(keysym)
		return
	}

	switch keysym.Sym {
	case sdl.K_q, sdl.K_ESCAPE:
		a.running = false
	case sdl.K_SLASH:
		// Check if shift is held for '?'
		if keysym.Mod&sdl.KMOD_SHIFT != 0 {
			a.showHelp = true
		}
	case sdl.K_3:
		// Check if shift is held for '#' (Shift+3 on US keyboards)
		if keysym.Mod&sdl.KMOD_SHIFT != 0 {
			// Get current VFO mode to determine if we should show prompt
			ctlVfo := a.model.status.CtlVfo
			currentMode := a.model.status.Vfos[ctlVfo].Mode

			// Only show prompt in memory or vfo modes
			if currentMode == "memory" || currentMode == "vfo" {
				// Initialize prompt state with current VFO values
				vfo := a.model.status.Vfos[ctlVfo]

				var inputValue string
				switch currentMode {
				case "memory":
					inputValue = fmt.Sprintf("%d", vfo.ChannelNumber)
				case "vfo":
					inputValue = vfo.Vfo.RxFreq
				}

				a.promptState = &PromptState{
					input:  inputValue,
					field:  0,
					shift:  getShiftIndex(vfo.Vfo.Shift),
					txTone: getToneIndex(vfo.Vfo.ToneFreq),
					rxTone: getToneIndex(vfo.Vfo.CTCSSFreq),
					error:  "",
				}
			}
		}
	case sdl.K_d:
		a.toggleBandMode()
	case sdl.K_TAB:
		a.toggleVFO()
	case sdl.K_LEFT:
		a.cycleMode(-1) // Previous mode
	case sdl.K_RIGHT:
		a.cycleMode(1) // Next mode
	case sdl.K_UP:
		a.handleUpDown(-1) // Up
	case sdl.K_DOWN:
		a.handleUpDown(1) // Down
	}
}

// handlePromptKeyPress handles keyboard input when the prompt is active
func (a *App) handlePromptKeyPress(keysym sdl.Keysym) {
	if a.promptState == nil {
		return
	}

	// Get current VFO mode
	ctlVfo := a.model.status.CtlVfo
	currentMode := a.model.status.Vfos[ctlVfo].Mode

	// Determine number of fields based on mode
	numFields := 1 // Channel mode has only 1 field
	if currentMode == "vfo" {
		numFields = 4 // VFO mode: freq, shift, txtone, rxtone
	}

	switch keysym.Sym {
	case sdl.K_ESCAPE:
		// Cancel prompt
		a.promptState = nil

	case sdl.K_RETURN:
		// Validate before submitting (VFO mode only)
		if currentMode == "vfo" {
			txToneValue := getToneValue(a.promptState.txTone)
			rxToneValue := getToneValue(a.promptState.rxTone)

			// Check for invalid tone configuration: TX without RX
			if rxToneValue != "" && txToneValue == "" {
				a.promptState.error = "Error: RX tone requires TX tone to be set"
				return
			}
		}

		// Clear any previous error and submit
		a.promptState.error = ""
		a.executePromptCommand()
		a.promptState = nil

	case sdl.K_TAB:
		// Navigate to next field (VFO mode only)
		if currentMode == "vfo" {
			a.promptState.field = (a.promptState.field + 1) % numFields
		}

	case sdl.K_UP:
		// Navigate to previous field or change value
		if currentMode == "vfo" && a.promptState.field > 0 {
			// If not on frequency field, navigate fields
			a.promptState.field = (a.promptState.field - 1 + numFields) % numFields
		}

	case sdl.K_DOWN:
		// Navigate to next field or change value
		if currentMode == "vfo" && a.promptState.field < numFields-1 {
			// If not on frequency field, navigate fields
			a.promptState.field = (a.promptState.field + 1) % numFields
		}

	case sdl.K_LEFT:
		// Decrease value for current field
		if currentMode == "vfo" {
			a.promptState.error = "" // Clear error on change
			switch a.promptState.field {
			case 1: // Shift
				a.promptState.shift = (a.promptState.shift - 1 + 3) % 3
			case 2: // TX Tone
				initToneKeys()
				a.promptState.txTone--
				if a.promptState.txTone < -1 {
					a.promptState.txTone = len(toneKeys) - 1
				}
			case 3: // RX Tone
				initToneKeys()
				a.promptState.rxTone--
				if a.promptState.rxTone < -1 {
					a.promptState.rxTone = len(toneKeys) - 1
				}
			}
		}

	case sdl.K_RIGHT:
		// Increase value for current field
		if currentMode == "vfo" {
			a.promptState.error = "" // Clear error on change
			switch a.promptState.field {
			case 1: // Shift
				a.promptState.shift = (a.promptState.shift + 1) % 3
			case 2: // TX Tone
				initToneKeys()
				a.promptState.txTone = (a.promptState.txTone + 1) % (len(toneKeys) + 1)
				if a.promptState.txTone >= len(toneKeys) {
					a.promptState.txTone = -1
				}
			case 3: // RX Tone
				initToneKeys()
				a.promptState.rxTone = (a.promptState.rxTone + 1) % (len(toneKeys) + 1)
				if a.promptState.rxTone >= len(toneKeys) {
					a.promptState.rxTone = -1
				}
			}
		}

	case sdl.K_BACKSPACE:
		// Delete last character (only on frequency/channel field)
		if a.promptState.field == 0 && len(a.promptState.input) > 0 {
			a.promptState.input = a.promptState.input[:len(a.promptState.input)-1]
		}

	default:
		// Handle character input (only on frequency/channel field)
		if a.promptState.field == 0 {
			char := a.getCharFromKeysym(keysym)
			if char != 0 {
				a.promptState.input += string(char)
			}
		}
	}
}

// toggleVFO switches between VFO A (0) and VFO B (1)
func (a *App) toggleVFO() {
	// Determine new VFO (toggle between 0 and 1)
	currentVfo := a.model.status.CtlVfo
	newVfo := 1 - currentVfo // 0 -> 1, 1 -> 0

	// Execute kwctl vfo command
	a.executeVfoCommand(newVfo)
}

// executeVfoCommand executes the kwctl vfo command asynchronously
func (a *App) executeVfoCommand(vfo int) {
	if a.model.kwctl == nil {
		a.logger.Error("kwctl not initialized, cannot switch VFO")
		return
	}

	// Execute asynchronously to avoid blocking UI
	go func() {
		if err := a.model.kwctl.Run("vfo", fmt.Sprintf("%d", vfo)); err != nil {
			a.logger.Error("failed to switch VFO", "vfo", vfo, "error", err)
		} else {
			a.logger.Info("switched VFO", "vfo", vfo)
		}
	}()
}

// toggleBandMode toggles between single and dual band mode
func (a *App) toggleBandMode() {
	// Determine new band mode (toggle between "single" and "dual")
	currentMode := a.model.status.BandMode
	var newMode string
	if currentMode == "single" {
		newMode = "dual"
	} else {
		newMode = "single"
	}

	// Execute kwctl bands command
	a.executeBandModeCommand(newMode)
}

// executeBandModeCommand executes the kwctl bands command asynchronously
func (a *App) executeBandModeCommand(mode string) {
	if a.model.kwctl == nil {
		a.logger.Error("kwctl not initialized, cannot change band mode")
		return
	}

	// Execute asynchronously to avoid blocking UI
	go func() {
		if err := a.model.kwctl.Run("bands", mode); err != nil {
			a.logger.Error("failed to change band mode", "mode", mode, "error", err)
		} else {
			a.logger.Info("changed band mode", "mode", mode)
		}
	}()
}

// cycleMode cycles through VFO modes (vfo, memory, call, wx)
func (a *App) cycleMode(direction int) {
	modes := []string{"vfo", "memory", "call", "wx"}

	// Get current control VFO and its mode
	ctlVfo := a.model.status.CtlVfo
	currentMode := a.model.status.Vfos[ctlVfo].Mode

	// Find current mode index
	currentIdx := 0
	for i, mode := range modes {
		if mode == currentMode {
			currentIdx = i
			break
		}
	}

	// Calculate new mode index with wraparound
	newIdx := (currentIdx + direction + len(modes)) % len(modes)
	newMode := modes[newIdx]

	// Execute mode change command
	a.executeModeCommand(ctlVfo, newMode)
}

// executeModeCommand executes the kwctl mode command asynchronously
func (a *App) executeModeCommand(vfo int, mode string) {
	if a.model.kwctl == nil {
		a.logger.Error("kwctl not initialized, cannot change mode")
		return
	}

	// Execute asynchronously to avoid blocking UI
	go func() {
		if err := a.model.kwctl.Run("--vfo", fmt.Sprintf("%d", vfo), "mode", mode); err != nil {
			a.logger.Error("failed to change mode", "vfo", vfo, "mode", mode, "error", err)
		} else {
			a.logger.Info("changed mode", "vfo", vfo, "mode", mode)
		}
	}()
}

// handleUpDown handles up/down arrow keys (works in all modes)
func (a *App) handleUpDown(direction int) {
	// Map direction to command string
	var directionStr string
	if direction < 0 {
		directionStr = "up"
	} else {
		directionStr = "down"
	}

	// Execute up/down command
	a.executeUpDownCommand(directionStr)
}

// executeUpDownCommand executes the kwctl up/down command asynchronously
func (a *App) executeUpDownCommand(direction string) {
	if a.model.kwctl == nil {
		a.logger.Error("kwctl not initialized, cannot execute up/down")
		return
	}

	// Execute asynchronously to avoid blocking UI
	go func() {
		if err := a.model.kwctl.Run(direction); err != nil {
			a.logger.Error("failed to execute up/down", "direction", direction, "error", err)
		} else {
			a.logger.Info("executed up/down", "direction", direction)
		}
	}()
}

// executePromptCommand executes the appropriate command based on current mode
func (a *App) executePromptCommand() {
	if a.model.kwctl == nil || a.promptState == nil {
		a.logger.Error("kwctl not initialized or prompt state is nil")
		return
	}

	// Get current VFO and mode
	ctlVfo := a.model.status.CtlVfo
	currentMode := a.model.status.Vfos[ctlVfo].Mode

	// Capture all values before starting goroutine (promptState will be nil by caller)
	inputValue := a.promptState.input
	vfoNum := ctlVfo
	shift := a.promptState.shift
	txTone := a.promptState.txTone
	rxTone := a.promptState.rxTone

	// Execute asynchronously to avoid blocking UI
	go func() {
		switch currentMode {
		case "memory":
			// Memory mode: set channel
			if err := a.model.kwctl.Run("--vfo", fmt.Sprintf("%d", vfoNum), "channel", inputValue); err != nil {
				a.logger.Error("failed to set channel", "vfo", vfoNum, "channel", inputValue, "error", err)
			} else {
				a.logger.Info("set channel", "vfo", vfoNum, "channel", inputValue)
			}

		case "vfo":
			// VFO mode: tune to frequency with all parameters
			// Build command arguments
			args := []string{"--vfo", fmt.Sprintf("%d", vfoNum), "tune", "--rxfreq", inputValue}

			// Add shift
			shiftNames := []string{"simplex", "up", "down"}
			args = append(args, "--shift", shiftNames[shift])

			// Determine tone mode and add tone arguments
			rxToneValue := getToneValue(rxTone)
			txToneValue := getToneValue(txTone)

			if rxToneValue != "" && txToneValue != "" {
				// Both tones set: tsql mode
				args = append(args, "--tone-mode", "tsql")
				args = append(args, "--rxtone", rxToneValue)
				args = append(args, "--txtone", txToneValue)
			} else if txToneValue != "" {
				// Only RX tone set: tone mode
				args = append(args, "--tone-mode", "tone")
				args = append(args, "--txtone", txToneValue)
			}

			// Execute the command
			if err := a.model.kwctl.Run(args...); err != nil {
				a.logger.Error("failed to tune frequency", "vfo", vfoNum, "frequency", inputValue, "error", err)
			} else {
				a.logger.Info("tuned frequency", "vfo", vfoNum, "frequency", inputValue, "shift", shiftNames[shift])
			}
		}
	}()
}

// getCharFromKeysym converts SDL keysym to a character for prompt input
func (a *App) getCharFromKeysym(keysym sdl.Keysym) rune {
	if a.promptState == nil {
		return 0
	}

	// Get current VFO mode to determine allowed characters
	ctlVfo := a.model.status.CtlVfo
	currentMode := a.model.status.Vfos[ctlVfo].Mode

	// Handle digits 0-9
	if keysym.Sym >= sdl.K_0 && keysym.Sym <= sdl.K_9 {
		return rune('0' + (keysym.Sym - sdl.K_0))
	}

	// Handle keypad digits
	if keysym.Sym >= sdl.K_KP_0 && keysym.Sym <= sdl.K_KP_9 {
		return rune('0' + (keysym.Sym - sdl.K_KP_0))
	}

	// Handle decimal point (only in VFO mode)
	if currentMode == "vfo" {
		if keysym.Sym == sdl.K_PERIOD || keysym.Sym == sdl.K_KP_PERIOD {
			// Only allow one decimal point
			if len(a.promptState.input) > 0 && !containsDecimal(a.promptState.input) {
				return '.'
			}
		}
	}

	return 0
}

// containsDecimal checks if a string contains a decimal point
func containsDecimal(s string) bool {
	for _, c := range s {
		if c == '.' {
			return true
		}
	}
	return false
}

// render draws the entire UI
func (a *App) render() {
	// Clear screen with background color
	a.renderer.SetDrawColor(colorBackground.R, colorBackground.G, colorBackground.B, colorBackground.A)
	a.renderer.Clear()

	// Draw VFO panels (title removed to free up vertical space)
	a.drawVfoPanel(0, 10, 40, 380, 360)
	a.drawVfoPanel(1, 410, 40, 380, 360)

	// Draw status bar
	a.drawStatusBar()

	// Draw help overlay if active
	if a.showHelp {
		a.drawHelpOverlay()
	}

	// Draw prompt overlay if active
	if a.promptState != nil {
		a.drawPromptOverlay()
	}

	// Present the rendered frame
	a.renderer.Present()
}

// drawVfoPanel renders a single VFO display panel
func (a *App) drawVfoPanel(vfoIdx int, x, y, width, height int32) {
	vfo := a.model.status.Vfos[vfoIdx]

	// Determine if this VFO is inactive (single band mode, not control VFO)
	isInactive := a.model.status.BandMode == "single" && vfoIdx != a.model.status.CtlVfo

	// Calculate colors based on inactive state
	labelColor := colorAmberGlow
	freqColor := colorAmber
	if isInactive {
		labelColor = colorBorder
		freqColor = colorBorder
	}

	// Draw panel border
	borderColor := colorBorder
	if vfoIdx == a.model.status.CtlVfo {
		borderColor = colorAmber
	}
	a.drawRect(x, y, width, height, borderColor, false)

	// Draw VFO label
	label := fmt.Sprintf("VFO %c", 'A'+vfoIdx)
	a.drawText(label, a.fontMedium, labelColor, x+10, y+5)

	// Draw status indicators (PTT and CTL) as buttons
	indicatorX := x + 90
	if vfoIdx == a.model.status.PttVfo {
		a.drawIndicatorButton("PTT", indicatorX, y+5, true, isInactive)
		indicatorX += 65
	}
	if vfoIdx == a.model.status.CtlVfo {
		a.drawIndicatorButton("CTL", indicatorX, y+5, true, isInactive)
	}

	// Draw frequency (large display)
	freqY := y + 50
	freqText := a.formatFrequency(vfo.Vfo.RxFreq)
	a.drawText(freqText, a.fontLarge, freqColor, x+20, freqY)
	// Draw MHz label with smaller font below the frequency
	a.drawText("MHz", a.fontSmall, colorAmberDim, x+25, freqY+80)

	// Draw mode info
	infoY := freqY + 110
	//a.drawText(fmt.Sprintf("Mode: %s", vfo.Mode), a.fontSmall, colorAmberDim, x+20, infoY)

	// Draw channel with optional name
	var channelText string
	if vfo.Mode == "memory" {
		channelText = fmt.Sprintf("Channel: %d", vfo.ChannelNumber)
		if vfo.ChannelName != "" {
			channelText += " " + vfo.ChannelName
		}
	} else {
		channelText = "Channel: ---"
	}
	a.drawText(channelText, a.fontSmall, colorAmberDim, x+20, infoY+25)

	a.drawText(fmt.Sprintf("TX Power: %s", vfo.TxPower), a.fontSmall, colorAmberDim, x+20, infoY+50)
	a.drawText(fmt.Sprintf("Shift: %s", vfo.Vfo.Shift), a.fontSmall, colorAmberDim, x+20, infoY+75)

	if vfo.Vfo.Tone == "true" || vfo.Vfo.CTCSS == "true" {
		toneText := fmt.Sprintf("Tone: %s Hz", vfo.Vfo.ToneFreq)
		if vfo.Vfo.CTCSS == "true" {
			toneText = fmt.Sprintf("%s/%s", toneText, vfo.Vfo.CTCSSFreq)
		}
		a.drawText(toneText, a.fontSmall, colorAmberDim, x+20, infoY+100)
	}

	// Draw mode buttons (moved down to avoid overlap with TONE label)
	a.drawModeButtons(vfo.Mode, x+20, y+height-70, isInactive)
}

// drawIndicatorButton renders a single indicator button (PTT, CTL)
func (a *App) drawIndicatorButton(label string, x, y int32, active bool, dimmed bool) {
	buttonWidth := int32(55)
	buttonHeight := int32(24)

	// Draw button with appropriate style
	color := colorBorder
	if active && !dimmed {
		color = colorAmber
	}
	a.drawRect(x, y, buttonWidth, buttonHeight, color, active && !dimmed)

	// Draw text with appropriate color
	textColor := colorAmberDim
	if active && !dimmed {
		textColor = colorBackground
	} else if dimmed {
		textColor = colorBorder
	}
	a.drawText(label, a.fontSmall, textColor, x+8, y+4)
}

// drawModeButtons renders the VFO mode selection buttons
func (a *App) drawModeButtons(currentMode string, x, y int32, dimmed bool) {
	modes := []string{"vfo", "memory", "call", "wx"}
	buttonWidth := int32(70)
	buttonHeight := int32(30)
	spacing := int32(10)

	for i, mode := range modes {
		bx := x + int32(i)*(buttonWidth+spacing)
		color := colorBorder
		if mode == currentMode && !dimmed {
			color = colorAmber
		}
		a.drawRect(bx, y, buttonWidth, buttonHeight, color, mode == currentMode && !dimmed)

		// Center text in button
		textColor := colorAmberDim
		if mode == currentMode && !dimmed {
			textColor = colorBackground
		} else if dimmed {
			textColor = colorBorder
		}
		a.drawText(mode, a.fontSmall, textColor, bx+10, y+7)
	}
}

// drawStatusBar renders the bottom status bar
func (a *App) drawStatusBar() {
	y := int32(windowHeight - 40)

	if a.model.errorMsg != "" {
		a.drawText("ERROR: "+a.model.errorMsg, a.fontSmall, colorAmber, 20, y)
	} else {
		helpText := "[Q]/[ESC] Exit  [?] Help"
		a.drawText(helpText, a.fontSmall, colorAmberDim, 20, y)

		// Draw last update time
		if !a.model.lastUpdate.IsZero() {
			updateText := fmt.Sprintf("Updated: %s", a.model.lastUpdate.Format("15:04:05"))
			a.drawText(updateText, a.fontSmall, colorAmberDim, 600, y)
		}
	}
}

// drawHelpOverlay renders the help overlay panel
func (a *App) drawHelpOverlay() {
	// Draw semi-transparent background overlay
	overlayRect := sdl.Rect{X: 0, Y: 0, W: windowWidth, H: windowHeight}
	a.renderer.SetDrawBlendMode(sdl.BLENDMODE_BLEND)
	a.renderer.SetDrawColor(0, 0, 0, 180) // Semi-transparent black
	a.renderer.FillRect(&overlayRect)
	a.renderer.SetDrawBlendMode(sdl.BLENDMODE_NONE)

	// Draw centered help panel
	panelWidth := int32(600)
	panelHeight := int32(320)
	panelX := (windowWidth - panelWidth) / 2
	panelY := (windowHeight - panelHeight) / 2

	// Draw panel background
	a.renderer.SetDrawColor(colorBackground.R, colorBackground.G, colorBackground.B, colorBackground.A)
	a.renderer.FillRect(&sdl.Rect{X: panelX, Y: panelY, W: panelWidth, H: panelHeight})

	// Draw panel border
	a.drawRect(panelX, panelY, panelWidth, panelHeight, colorAmber, false)

	// Draw title
	titleY := panelY + 20
	a.drawText("Keyboard Commands", a.fontMedium, colorAmber, panelX+180, titleY)

	// Draw command list
	commandY := titleY + 50
	lineHeight := int32(30)

	commands := []struct {
		key  string
		desc string
	}{
		{"TAB", "Toggle VFO (A/B)"},
		{"←/→", "Cycle Mode (VFO/Memory/Call/WX)"},
		{"↑/↓", "Up/Down"},
		{"D", "Toggle Band Mode (Single/Dual)"},
		{"#", "Enter Channel/Frequency"},
		{"Q/ESC", "Exit"},
		{"?", "Show/Hide Help"},
	}

	for i, cmd := range commands {
		y := commandY + int32(i)*lineHeight
		a.drawText(cmd.key, a.fontSmall, colorAmberGlow, panelX+100, y)
		a.drawText(cmd.desc, a.fontSmall, colorAmberDim, panelX+200, y)
	}

	// Draw dismissal hint
	hintY := panelY + panelHeight - 40
	a.drawText("Press any key to dismiss", a.fontSmall, colorAmberDim, panelX+180, hintY)
}

// drawPromptOverlay renders the channel/frequency prompt overlay
func (a *App) drawPromptOverlay() {
	if a.promptState == nil {
		return
	}

	// Draw semi-transparent background overlay
	overlayRect := sdl.Rect{X: 0, Y: 0, W: windowWidth, H: windowHeight}
	a.renderer.SetDrawBlendMode(sdl.BLENDMODE_BLEND)
	a.renderer.SetDrawColor(0, 0, 0, 180) // Semi-transparent black
	a.renderer.FillRect(&overlayRect)
	a.renderer.SetDrawBlendMode(sdl.BLENDMODE_NONE)

	// Determine prompt text based on current mode
	ctlVfo := a.model.status.CtlVfo
	currentMode := a.model.status.Vfos[ctlVfo].Mode

	if currentMode == "memory" {
		// Simple channel input dialog
		a.drawChannelPrompt()
	} else {
		// Full frequency dialog with multiple fields
		a.drawFrequencyPrompt()
	}
}

// drawChannelPrompt draws the simple channel number prompt
func (a *App) drawChannelPrompt() {
	// Draw centered prompt panel
	panelWidth := int32(450)
	panelHeight := int32(200)
	panelX := (windowWidth - panelWidth) / 2
	panelY := (windowHeight - panelHeight) / 2

	// Draw panel background
	a.renderer.SetDrawColor(colorBackground.R, colorBackground.G, colorBackground.B, colorBackground.A)
	a.renderer.FillRect(&sdl.Rect{X: panelX, Y: panelY, W: panelWidth, H: panelHeight})

	// Draw panel border
	a.drawRect(panelX, panelY, panelWidth, panelHeight, colorAmber, false)

	// Draw title
	titleY := panelY + 25
	a.drawText("Enter Channel Number", a.fontMedium, colorAmber, panelX+105, titleY)
	a.drawText("(0-999)", a.fontSmall, colorAmberDim, panelX+185, titleY+30)

	// Draw input field
	inputY := panelY + 80
	inputFieldWidth := panelWidth - 80
	a.drawRect(panelX+40, inputY, inputFieldWidth, 40, colorAmber, false)

	// Draw input text
	inputText := a.promptState.input
	if inputText == "" {
		inputText = " " // Space to ensure field visibility
	}
	a.drawText(inputText, a.fontMedium, colorAmberGlow, panelX+50, inputY+8)

	// Draw instructions
	instructionsY := panelY + 145
	a.drawText("[Enter] Submit    [ESC] Cancel", a.fontSmall, colorAmberDim, panelX+90, instructionsY)
}

// drawFrequencyPrompt draws the multi-field frequency prompt
func (a *App) drawFrequencyPrompt() {
	// Draw centered prompt panel
	panelWidth := int32(480)
	panelHeight := int32(350) // Increased for error message and padding
	panelX := (windowWidth - panelWidth) / 2
	panelY := (windowHeight - panelHeight) / 2

	// Draw panel background
	a.renderer.SetDrawColor(colorBackground.R, colorBackground.G, colorBackground.B, colorBackground.A)
	a.renderer.FillRect(&sdl.Rect{X: panelX, Y: panelY, W: panelWidth, H: panelHeight})

	// Draw panel border
	a.drawRect(panelX, panelY, panelWidth, panelHeight, colorAmber, false)

	// Draw title
	titleY := panelY + 20
	a.drawText("Enter Frequency (MHz)", a.fontMedium, colorAmber, panelX+115, titleY)
	a.drawText("(100.0-1000.0)", a.fontSmall, colorAmberDim, panelX+165, titleY+28)

	// Field positions
	fieldY := panelY + 70
	lineHeight := int32(45)
	labelX := panelX + 30
	valueX := panelX + 180

	// Field 0: Frequency input
	fieldColor := colorAmberDim
	if a.promptState.field == 0 {
		fieldColor = colorAmberGlow
	}
	a.drawText("Frequency:", a.fontSmall, fieldColor, labelX, fieldY)
	inputText := a.promptState.input
	if inputText == "" {
		inputText = "_"
	}
	a.drawText(inputText, a.fontSmall, fieldColor, valueX, fieldY)
	if a.promptState.field == 0 {
		// Draw underline for active field
		a.drawRect(valueX, fieldY+20, 250, 2, colorAmberGlow, true)
	}

	// Field 1: Shift
	fieldY += lineHeight
	fieldColor = colorAmberDim
	if a.promptState.field == 1 {
		fieldColor = colorAmberGlow
	}
	a.drawText("Shift:", a.fontSmall, fieldColor, labelX, fieldY)
	shiftNames := []string{"Simplex", "Up", "Down"}
	shiftText := fmt.Sprintf("< %s >", shiftNames[a.promptState.shift])
	a.drawText(shiftText, a.fontSmall, fieldColor, valueX, fieldY)

	// Field 2: TX Tone
	fieldY += lineHeight
	fieldColor = colorAmberDim
	if a.promptState.field == 2 {
		fieldColor = colorAmberGlow
	}
	a.drawText("TX Tone:", a.fontSmall, fieldColor, labelX, fieldY)
	txToneText := fmt.Sprintf("< %s >", getToneDisplay(a.promptState.txTone))
	a.drawText(txToneText, a.fontSmall, fieldColor, valueX, fieldY)

	// Field 3: RX Tone
	fieldY += lineHeight
	fieldColor = colorAmberDim
	if a.promptState.field == 3 {
		fieldColor = colorAmberGlow
	}
	a.drawText("RX Tone:", a.fontSmall, fieldColor, labelX, fieldY)
	rxToneText := fmt.Sprintf("< %s >", getToneDisplay(a.promptState.rxTone))
	a.drawText(rxToneText, a.fontSmall, fieldColor, valueX, fieldY)

	// Draw error message if present
	if a.promptState.error != "" {
		errorY := panelY + panelHeight - 75
		a.drawText(a.promptState.error, a.fontSmall, colorAmber, panelX+30, errorY)
	}

	// Draw instructions
	instructionsY := panelY + panelHeight - 45
	a.drawText("[Tab/↑/↓] Navigate  [←/→] Select", a.fontSmall, colorAmberDim, panelX+55, instructionsY)
	a.drawText("[Enter] Submit      [ESC] Cancel", a.fontSmall, colorAmberDim, panelX+55, instructionsY+18)
}

// drawText renders text at the specified position
func (a *App) drawText(text string, font *ttf.Font, color sdl.Color, x, y int32) {
	if font == nil {
		return
	}

	surface, err := font.RenderUTF8Blended(text, color)
	if err != nil {
		return
	}
	defer surface.Free()

	texture, err := a.renderer.CreateTextureFromSurface(surface)
	if err != nil {
		return
	}
	defer texture.Destroy()

	a.renderer.Copy(texture, nil, &sdl.Rect{X: x, Y: y, W: surface.W, H: surface.H}) //nolint:errcheck
}

// drawRect draws a rectangle, optionally filled
func (a *App) drawRect(x, y, width, height int32, color sdl.Color, filled bool) {
	rect := sdl.Rect{X: x, Y: y, W: width, H: height}
	a.renderer.SetDrawColor(color.R, color.G, color.B, color.A)

	if filled {
		a.renderer.FillRect(&rect)
	} else {
		a.renderer.DrawRect(&rect)
	}
}
