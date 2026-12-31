package main

import (
	"fmt"
	"os"
	"syscall"
)

func poweroff(code int) {
	syscall.Sync()
	syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	os.Exit(code)
}

func main() {
	fmt.Println("step: create")
	f, err := os.CreateTemp(".", "uring-*")
	if err != nil {
		fmt.Println("create-error", err)
		poweroff(1)
	}
	name := f.Name()
	fmt.Println("step: write", name)
	n, err := f.Write([]byte("hello-uring"))
	if err != nil {
		fmt.Println("write-error", err)
		poweroff(1)
	}
	fmt.Println("step: close")
	if err := f.Close(); err != nil {
		fmt.Println("close-error", err)
		poweroff(1)
	}
	fmt.Println("step: read")
	data, err := os.ReadFile(name)
	if err != nil {
		fmt.Println("read-error", err)
		poweroff(1)
	}
	if string(data) != "hello-uring" {
		fmt.Printf("bad-data %q\n", data)
		poweroff(1)
	}
	fmt.Println("step: remove")
	if err := os.Remove(name); err != nil {
		fmt.Println("remove-error", err)
		poweroff(1)
	}
	fmt.Printf("uring-file-ok n=%d data=%q\n", n, data)
	poweroff(0)
}
