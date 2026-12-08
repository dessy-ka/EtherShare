package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"os"

	appservice "ethershare/backend/app"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	notificationService := notifications.New()
	svc, err := appservice.NewService(logger, notificationService)
	if err != nil {
		logger.Error("failed to initialize EtherShare service", "error", err)
		os.Exit(1)
	}

	distFS, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		logger.Error("failed to load embedded frontend assets", "error", err)
		os.Exit(1)
	}

	app := application.New(application.Options{
		Name:        "EtherShare",
		Description: "Zero-configuration peer-to-peer Ethernet file transfer",
		Services: []application.Service{
			application.NewService(svc),
			application.NewService(notificationService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(distFS),
		},
		OnShutdown: func() {
			svc.Shutdown()
		},
	})

	svc.SetApp(app)

	if err := svc.Startup(context.Background()); err != nil {
		logger.Error("service startup failed", "error", err)
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:          "EtherShare",
		Width:          1180,
		Height:         760,
		MinWidth:       840,
		MinHeight:      600,
		EnableFileDrop: true,
		URL:            "/",
	})

	win.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		dropped := event.Context().DroppedFiles()
		if len(dropped) > 0 {
			svc.HandleDroppedFiles(dropped)
		}
	})

	if err := app.Run(); err != nil {
		logger.Error("application exited with error", "error", err)
		os.Exit(1)
	}
}
