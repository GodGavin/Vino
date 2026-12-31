// Command myosentry is the MyOS module entry point for MinIO (community
// edition, https://github.com/minio/minio, AGPL-3.0). MinIO's own main
// package calls cmd.Main(os.Args) and expects the usual
// `minio server <dir> ...` command line; a MyOS module's main.main runs
// inside the host process and receives the host's arguments, so this wrapper
// supplies MinIO's arguments itself. The host environment can override the
// defaults:
//
//	MYOS_MINIO_DATA     data directory (default <repo>/.gotmp/minio-data)
//	MYOS_MINIO_ADDR     S3 API listen address (default 127.0.0.1:19000)
//	MYOS_MINIO_CONSOLE  web console listen address (default 127.0.0.1:19001)
//
// MINIO_ROOT_USER / MINIO_ROOT_PASSWORD are read by MinIO from the host
// environment as usual.
package main

import (
	"os"

	// MUST be first import: MinIO's init package (same as the upstream main).
	_ "github.com/minio/minio/internal/init"

	minio "github.com/minio/minio/cmd"
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	data := envOr("MYOS_MINIO_DATA", "C:/Users/gaowei1-tw/gofork-myos/.gotmp/minio-data")
	addr := envOr("MYOS_MINIO_ADDR", "127.0.0.1:19000")
	console := envOr("MYOS_MINIO_CONSOLE", "127.0.0.1:19001")
	args := []string{"minio", "server", data, "--address", addr, "--console-address", console}
	os.Args = args
	minio.Main(args)
}
