// Command aylmeri-desktop is the Aylmeri desktop application: a native
// window whose interface is drawn by the system's web view from files
// built into this program. It opens no network listener and loads
// nothing from the network to draw itself.
package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"

	"github.com/montagoc/aylmeri"
	"github.com/montagoc/aylmeri/internal/config"
)

//go:embed all:ui
var assets embed.FS

//go:embed packaging/icons/aylmeri-256.png
var windowIcon []byte

// AppID is the application's name to the desktop: its window class, its
// desktop entry and its icon all use it.
const AppID = "io.github.montagoc.aylmeri"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println("Aylmeri", aylmeri.Version)
		return
	}
	paths := config.DefaultPaths()
	b := newBridge(paths)

	width, height := 1320, 860
	if w, ok := b.window["width"].(float64); ok && w >= 880 && w <= 10000 {
		width = int(w)
	}
	if h, ok := b.window["height"].(float64); ok && h >= 560 && h <= 10000 {
		height = int(h)
	}
	state := options.Normal
	if m, _ := b.window["maximised"].(bool); m {
		state = options.Maximised
	}
	background := options.NewRGB(0x15, 0x17, 0x1a)
	if b.theme == "light" {
		background = options.NewRGB(0xff, 0xff, 0xff)
	}
	// One window per data folder: a second launch brings the first forward.
	sum := sha256.Sum256([]byte(paths.Data))
	lock := AppID + "-" + hex.EncodeToString(sum[:6])

	err := wails.Run(&options.App{
		Title:              "Aylmeri",
		Width:              width,
		Height:             height,
		MinWidth:           880,
		MinHeight:          560,
		WindowStartState:   state,
		BackgroundColour:   background,
		AssetServer:        &assetserver.Options{Assets: assets},
		Bind:               []interface{}{b},
		OnStartup:          b.startup,
		OnDomReady:         b.domReady,
		OnBeforeClose:      b.beforeClose,
		OnShutdown:         b.shutdown,
		LogLevel:           logger.ERROR,
		LogLevelProduction: logger.ERROR,
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: lock,
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { b.raise() }},
		Linux: &linux.Options{ProgramName: AppID, Icon: windowIcon},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri:", err)
		os.Exit(1)
	}
}
