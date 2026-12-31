// Command myosentry is the MyOS module entry point of the silo crossos
// application. The upstream main() only calls cmd.Main(os.Args); a MyOS module
// shares the host process's argv, so this entry supplies the server arguments
// from MYOS_SILO_* environment variables (data dir, S3 address, console
// address) and then calls the upstream cmd.Main with them. No silo logic is
// changed: it is the same cmd.Main the upstream main.go calls.
package main

import (
	"os"

	// MUST be first import: silo's init package (same as the upstream main).
	_ "github.com/minio/minio/internal/init"

	silo "github.com/minio/minio/cmd"
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	data := envOr("MYOS_SILO_DATA", "C:/Users/gaowei1-tw/gofork-myos/.gotmp/silo-data")
	addr := envOr("MYOS_SILO_ADDR", "127.0.0.1:19000")
	console := envOr("MYOS_SILO_CONSOLE", "127.0.0.1:19001")
	args := []string{"silo", "server", data, "--address", addr, "--console-address", console}
	os.Args = args
	silo.Main(args)
}
