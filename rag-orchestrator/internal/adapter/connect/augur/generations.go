package augur

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
)

const (
	answerDeadline = 10 * time.Minute
	// One answer being read plus one left behind.
	maxAnswersPerUser = 2
	// Leaves room to save inside the 10 s between the stop signal and the kill.
	shutdownGrace = 5 * time.Second
)

// generations bounds answers that keep running after their reader has left: each has a deadline, each user a cap, and stopping ends the rest.
type generations struct {
	mu      sync.Mutex
	perUser map[uuid.UUID]int
	closed  bool
	running sync.WaitGroup
	stopCtx context.Context
	stop    context.CancelFunc
}

func newGenerations() *generations {
	stopCtx, stop := context.WithCancel(context.Background())
	return &generations{perUser: make(map[uuid.UUID]int), stopCtx: stopCtx, stop: stop}
}

// start returns a context that outlives the request, and the function that gives the place back.
func (g *generations) start(ctx context.Context, userID uuid.UUID) (context.Context, func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, nil, connect.NewError(connect.CodeUnavailable, errors.New("the server is restarting"))
	}
	if g.perUser[userID] >= maxAnswersPerUser {
		return nil, nil, connect.NewError(connect.CodeResourceExhausted, errors.New("your earlier questions are still being answered"))
	}
	g.perUser[userID]++
	g.running.Add(1)

	genCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerDeadline)
	unhook := context.AfterFunc(g.stopCtx, cancel)
	return genCtx, func() {
		unhook()
		cancel()
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.perUser[userID]--; g.perUser[userID] == 0 {
			delete(g.perUser, userID)
		}
		g.running.Done()
	}, nil
}

// shutdown refuses new answers, gives running ones a short grace, then stops them and waits for their saves.
func (g *generations) shutdown(ctx context.Context) error {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()

	finished := make(chan struct{})
	go func() {
		g.running.Wait()
		close(finished)
	}()

	grace := time.AfterFunc(shutdownGrace, g.stop)
	defer grace.Stop()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		g.stop()
		return ctx.Err()
	}
}
