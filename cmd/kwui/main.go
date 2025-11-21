package main

import (
	"log/slog"
	"os"

	flag "github.com/spf13/pflag"
	"github.com/veandco/go-sdl2/sdl"

	"github.com/larsks/gobot/tools"
)

const (
	windowWidth  = 800
	windowHeight = 480
	windowTitle  = "KENWOOD Radio Control"
)

func main() {
	// Parse command-line flags
	kwctlCmd := flag.StringP("kwctl-command", "k", tools.GetenvWithDefault("KWUI_KWCTL_COMMAND", "kwctl"), "command line to execute kwctl (e.g., 'ssh radio kwctl')")
	verbose := flag.BoolP("verbose", "v", false, "enable verbose logging")
	scale := flag.Float64P("scale", "s", tools.GetenvWithDefault("KWUI_SCALE", 1.0), "UI scale factor (0.5-4.0)")
	flag.Parse()

	// Validate scale factor
	if *scale < 0.5 || *scale > 4.0 {
		slog.Error("scale factor must be between 0.5 and 4.0", "scale", *scale)
		os.Exit(1)
	}

	// Configure log level based on verbose flag
	logLevel := slog.LevelInfo
	if *verbose {
		logLevel = slog.LevelDebug
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel,
	}))
	slog.SetDefault(logger)

	if err := run(*kwctlCmd, *scale, logger); err != nil {
		logger.Error("application error", "error", err)
		os.Exit(1)
	}
}

func run(kwctlCmd string, scale float64, logger *slog.Logger) error {
	windowFlags := uint32(sdl.WINDOW_SHOWN)

	// Try to initialize SDL with appropriate video driver for console
	if os.Getenv("SDL_VIDEODRIVER") == "" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		logger.Info("on console, attempting to use kmsdrm driver")
		os.Setenv("SDL_VIDEODRIVER", "kmsdrm")
		windowFlags = sdl.WINDOW_FULLSCREEN
	}

	if err := sdl.Init(sdl.INIT_VIDEO); err != nil {
		return err
	}
	defer sdl.Quit()

	// Calculate scaled window dimensions (ignored in fullscreen mode)
	scaledWidth := int32(float64(windowWidth) * scale)
	scaledHeight := int32(float64(windowHeight) * scale)

	window, err := sdl.CreateWindow(
		windowTitle,
		sdl.WINDOWPOS_UNDEFINED,
		sdl.WINDOWPOS_UNDEFINED,
		scaledWidth,
		scaledHeight,
		windowFlags,
	)
	if err != nil {
		return err
	}
	defer window.Destroy()

	// Use software renderer for KMSDRM compatibility
	renderer, err := sdl.CreateRenderer(window, -1, sdl.RENDERER_SOFTWARE)
	if err != nil {
		return err
	}
	logger.Info("using software renderer for KMSDRM compatibility")
	defer renderer.Destroy()

	// Set render scale quality to linear for smooth scaling
	sdl.SetHint(sdl.HINT_RENDER_SCALE_QUALITY, "1")

	// Apply renderer scaling to scale the UI content
	if scale != 1.0 {
		if err := renderer.SetScale(float32(scale), float32(scale)); err != nil {
			return err
		}
		logger.Info("UI scaling applied", "scale", scale, "window_width", scaledWidth, "window_height", scaledHeight)
	}

	app := NewApp(renderer, kwctlCmd, logger)
	if err := app.Init(); err != nil {
		return err
	}
	defer app.Cleanup()

	app.Run()
	return nil
}
