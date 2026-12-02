//go:build windows

package pager

import (
	"os"
	"os/signal"
)

func notifyResize(_ chan<- os.Signal) {}

func stopResize(_ chan<- os.Signal) {}

func notifyInterrupt(ch chan<- os.Signal) {
	signal.Notify(ch, os.Interrupt)
}

func stopInterrupt(ch chan<- os.Signal) {
	signal.Stop(ch)
}
