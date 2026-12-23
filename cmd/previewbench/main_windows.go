// Command previewbench runs only the editor renderer in an isolated Wails WebView2.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing/fstest"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func main() {
	if len(os.Args) != 3 {
		panic("expected benchmark directory and width")
	}
	root := os.Args[1]
	width := os.Args[2]
	switch width {
	case "1280", "1920", "3840":
	default:
		panic("invalid resolution")
	}
	code, err := os.ReadFile(filepath.Join(root, "bench.js"))
	if err != nil {
		panic(err)
	}
	seconds, _ := strconv.Atoi(os.Getenv("DZX_PREVIEW_SECONDS"))
	if seconds < 5 || seconds > 28800 {
		seconds = 12
	}
	html := fmt.Sprintf(`<!doctype html><body style="margin:0;background:#111;color:white"><canvas id="preview" style="width:100%%"></canvas><script>window.benchSeconds=%d;window.benchWidth=%s</script><script src="/bench.js"></script>`, seconds, width)
	assets := fstest.MapFS{"index.html": {Data: []byte(html)}, "bench.js": {Data: code}}
	err = wails.Run(&options.App{Title: "DezuxkStudio • GPU benchmark " + width, Width: 1000, Height: 640,
		Windows:     &windows.Options{WebviewUserDataPath: filepath.Join(root, "profile-"+width)},
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup: func(ctx context.Context) {
			runtime.EventsOnce(ctx, "result", func(args ...interface{}) {
				if len(args) > 0 {
					if err := os.WriteFile(filepath.Join(root, width+".json"), []byte(fmt.Sprint(args[0])), 0600); err != nil {
						fmt.Fprintln(os.Stderr, err)
					}
				}
				runtime.Quit(ctx)
			})
			go func() {
				select {
				case <-ctx.Done():
				case <-time.After(time.Duration(seconds+35) * time.Second):
					runtime.Quit(ctx)
				}
			}()
		}})
	if err != nil {
		panic(err)
	}
}
