//go:build windows

package main

import "os"

func socketGID(os.FileInfo) string { return "" }
