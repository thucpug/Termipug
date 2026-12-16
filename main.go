package main

import (
	"embed"
	"log"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	opts := &options.App{
		Title:            "Termipug",
		Width:            1280,
		Height:           800,
		MinWidth:         760,
		MinHeight:        520,
		Frameless:        true,
		BackgroundColour: &options.RGBA{R: 0x17, G: 0x18, B: 0x1C, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnDomReady:       app.domReady,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		// Not DisableWebViewDrop: on Windows Wails gets the paths from the drop
		// event of the page, which that option turns off. frontend/src/lib/drop.svelte.ts
		// keeps the webview from opening dropped files.
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               app.instanceID(),
			OnSecondInstanceLaunch: app.secondInstance,
		},
		Windows: &windows.Options{
			Theme:                windows.Dark,
			DisablePinchZoom:     true,
			IsZoomControlEnabled: false,
			WebviewUserDataPath:  filepath.Join(app.localDir, "webview"),
		},
	}
	if err := wails.Run(opts); err != nil {
		log.Fatal(err)
	}
}
