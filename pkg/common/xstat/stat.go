package xstat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/mem"
)

const (
	RefreshInterval = time.Minute
	MemoryMByte     = 1024 * 1024
	MemoryGigabyte  = 1024 * 1024 * 1024
)

type Usage struct {
	CPUPercent        float64
	MemoryAvailable   uint64
	MemoryUsedPercent float64
	Goroutines        int
	Runtime           runtime.MemStats
}

// Collect samples host CPU over one second and reports Go runtime memory usage.
func Collect(ctx context.Context) (Usage, error) {
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return Usage{}, err
	}
	percentages, err := cpu.PercentWithContext(ctx, time.Second, false)
	if err != nil {
		return Usage{}, err
	}
	if len(percentages) == 0 {
		return Usage{}, errors.New("cpu sample is empty")
	}
	usage := Usage{CPUPercent: percentages[0], MemoryAvailable: vm.Available, MemoryUsedPercent: vm.UsedPercent, Goroutines: runtime.NumGoroutine()}
	runtime.ReadMemStats(&usage.Runtime)
	return usage, nil
}

// Run logs periodic samples until cancellation. Importing xstat starts no goroutines.
func Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return errors.New("statistics interval must be positive")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			usage, err := Collect(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				log.Printf("collect system usage: %v", err)
				continue
			}
			log.Print(usage.String())
		}
	}
}

func (u Usage) String() string {
	return fmt.Sprintf("CPU UsedPercent=%.2f%%, NumGoroutine=%d, MEMORY: Available=%dMB, UsedPercent=%.2f%%, Alloc=%dMB, TotalAlloc=%dMB, Sys=%dMB, NumGC=%d, HeapObjects=%d",
		u.CPUPercent, u.Goroutines, u.MemoryAvailable/MemoryMByte, u.MemoryUsedPercent,
		u.Runtime.Alloc/MemoryMByte, u.Runtime.TotalAlloc/MemoryMByte, u.Runtime.Sys/MemoryMByte, u.Runtime.NumGC, u.Runtime.HeapObjects)
}
