package commands

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
)

type testInstance struct {
	initialize func() error
	runLoop    func()
	destroy    func()
}

func (i *testInstance) Initialize() error { return i.initialize() }
func (i *testInstance) RunLoop()          { i.runLoop() }
func (i *testInstance) Destroy()          { i.destroy() }

func preserveGlobals(t *testing.T) {
	t.Helper()
	inst, signals := GMainInst, GSignal
	t.Cleanup(func() { GMainInst, GSignal = inst, signals })
}

func TestRunTermination(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			preserveGlobals(t)
			initialized, destroyed := false, 0
			loopDone := make(chan struct{})
			inst := &testInstance{
				initialize: func() error { initialized = true; return nil },
				runLoop: func() {
					// Unrelated signals must not skip cleanup or terminate the runner.
					GSignal <- syscall.SIGUSR1
					GSignal <- sig
					close(loopDone)
				},
				destroy: func() { destroyed++ },
			}
			Run(inst)
			<-loopDone
			if !initialized || destroyed != 1 || GMainInst != inst {
				t.Fatalf("initialized=%v, destroyed=%d, instance=%v", initialized, destroyed, GMainInst)
			}
			if len(GSignal) != 0 {
				t.Fatal("Run returned before consuming the termination signal")
			}
		})
	}
}

func TestRunPreservesGOMAXPROCS(t *testing.T) {
	preserveGlobals(t)
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	observed := make(chan int, 1)
	Run(&testInstance{
		initialize: func() error { observed <- runtime.GOMAXPROCS(0); return nil },
		runLoop:    func() { GSignal <- syscall.SIGTERM },
		destroy:    func() {},
	})
	if got := <-observed; got != 1 {
		t.Fatalf("GOMAXPROCS changed to %d; want 1", got)
	}
}

func TestRunInitializationFailure(t *testing.T) {
	preserveGlobals(t)
	want := errors.New("initialization failed")
	defer func() {
		if got := recover(); got != want {
			t.Fatalf("panic=%v; want %v", got, want)
		}
	}()
	Run(&testInstance{
		initialize: func() error { return want },
		runLoop:    func() { t.Error("RunLoop called after initialization failed") },
		destroy:    func() { t.Error("Destroy called after initialization failed") },
	})
}

func TestRunNilInstance(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic for nil instance")
		}
	}()
	Run(nil)
}

func TestRunSignalDuringInitialization(t *testing.T) {
	const helperEnv = "COMMANDS_SIGNAL_INIT_HELPER"
	if os.Getenv(helperEnv) == "1" {
		destroyed := false
		Run(&testInstance{
			initialize: func() error {
				process, err := os.FindProcess(os.Getpid())
				if err != nil {
					return err
				}
				if err := process.Signal(syscall.SIGTERM); err != nil {
					return err
				}
				select {
				case sig := <-GSignal:
					GSignal <- sig
				case <-time.After(5 * time.Second):
					return errors.New("termination signal was not buffered during initialization")
				}
				return nil
			},
			runLoop: func() {},
			destroy: func() { destroyed = true },
		})
		if !destroyed {
			t.Fatal("termination signal did not trigger cleanup")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunSignalDuringInitialization$", "-test.timeout=10s")
	cmd.Env = append(os.Environ(), helperEnv+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("signal during initialization: %v\n%s", err, output)
	}
}
