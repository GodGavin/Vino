package main

import "os"

const dataPath = "research/proto/build/mod8-meta.myx"

func Run() int {
	b, err := os.ReadFile(dataPath)
	if err != nil {
		return -1
	}
	return len(b)
}
