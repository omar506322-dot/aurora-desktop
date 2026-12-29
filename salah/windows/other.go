//go:build !windows

package main

import (
	"fmt"
	"os"
	"time"
)

var shut = make(chan bool, 1)

func showBanner(t, s string) (bool, error) {
	fmt.Println("BANNER", t, "|", s)
	select {
	case v := <-shut:
		return v, nil
	case <-time.After(3 * time.Second):
		return os.Getenv("STOPPED") == "1", nil
	}
}
func closeBanner() {
	select {
	case shut <- false:
	default:
	}
}
func openWindow(url, dir string) error { fmt.Println("OPEN", url); return nil }
func main() {
	if err := run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("END")
}
