package commands

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
)

var (
	GMainInst MainInstance
	GSignal   chan os.Signal
)

type MainInstance interface {
	Initialize() error
	RunLoop()
	Destroy()
}

func Run(inst MainInstance) {
	if inst == nil {
		panic(errors.New("inst is nil, exit"))
	}

	// Buffer termination signals during initialization as well as normal operation.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	GSignal = signals

	err := inst.Initialize()
	if err != nil {
		panic(err)
	}
	GMainInst = inst
	defer inst.Destroy()

	go inst.RunLoop()

	for {
		s, ok := <-signals
		if !ok {
			return
		}
		switch s {
		case syscall.SIGINT, syscall.SIGTERM:
			return
		}
	}
}
