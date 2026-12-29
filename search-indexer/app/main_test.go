package main

import (
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestShutdownContext_EndsOnEverySignalThatStopsTheProcess(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			// Keeps the test process alive when the context does not claim the signal.
			received := make(chan os.Signal, 1)
			signal.Notify(received, sig)
			defer signal.Stop(received)

			ctx, stop := shutdownContext()
			defer stop()
			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Fatalf("send %v: %v", sig, err)
			}
			<-received

			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
				t.Errorf("%v did not start the shutdown", sig)
			}
		})
	}
}
