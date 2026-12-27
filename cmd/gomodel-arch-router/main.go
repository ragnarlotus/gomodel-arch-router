//go:debug multipathtcp=0

package main

import (
	"context"
	_ "embed"
	"net"
	"net/url"
	"os"

	"github.com/enterpilot/gomodel/config"
	"github.com/enterpilot/gomodel/ext"
	"github.com/enterpilot/gomodel/run"
	"github.com/labstack/echo/v5"

	"github.com/ragnarlotus/gomodel-arch-router/internal/decisions"
)

// Provided by scripts/build.sh from the pinned upstream model card.
//go:embed arch-router-readme.md
var modelCard string

func main() {
	registry := ext.Default
	err := run.Run(context.Background(), run.Options{
		ProductName: "gomodel-arch-router",
		Extensions: registry,
		SetupConfig: func(_ context.Context, result *config.LoadResult) error {
			template, err := decisions.ParseTemplate(modelCard)
			if err != nil {
				return err
			}
			server := result.Config.Server
			endpoint := (&url.URL{
				Scheme: server.Scheme(),
				Host: net.JoinHostPort("127.0.0.1", server.Port),
				Path: config.JoinBasePath(server.BasePath, "/v1/chat/completions"),
			}).String()
			handler := decisions.NewHandler(template, endpoint, server.UserPathHeader)
			registry.RegisterRoutes(func(e *echo.Echo) {
				e.POST(decisions.Path, func(c *echo.Context) error {
					handler.ServeHTTP(c.Response(), c.Request())
					return nil
				})
			})
			return nil
		},
	})
	if code := run.ExitCode(err); code != 0 {
		os.Exit(code)
	}
}
