// MyOS crossos adapter: the Windows CPU implementation runs in the platform
// module (myos/siloplat/gopsutilwin -> upstream gopsutil cpu_windows.go); this
// file forwards and converts the gopsys data types to this package's types.
// Upstream files unchanged.

//go:build myos

package cpu

import (
	"context"

	"myos/siloplat/gopsys"
	plat "myos/siloplat/gopsutilwin"
)

func fromPlatTimes(in []gopsys.TimesStat) []TimesStat {
	out := make([]TimesStat, len(in))
	for i, t := range in {
		out[i] = TimesStat{
			CPU: t.CPU, User: t.User, System: t.System, Idle: t.Idle, Nice: t.Nice,
			Iowait: t.Iowait, Irq: t.Irq, Softirq: t.Softirq, Steal: t.Steal,
			Guest: t.Guest, GuestNice: t.GuestNice,
		}
	}
	return out
}

func fromPlatInfo(in []gopsys.InfoStat) []InfoStat {
	out := make([]InfoStat, len(in))
	for i, t := range in {
		out[i] = InfoStat{
			CPU: t.CPU, VendorID: t.VendorID, Family: t.Family, Model: t.Model,
			Stepping: t.Stepping, PhysicalID: t.PhysicalID, CoreID: t.CoreID,
			Cores: t.Cores, ModelName: t.ModelName, Mhz: t.Mhz, CacheSize: t.CacheSize,
			Flags: append([]string(nil), t.Flags...), Microcode: t.Microcode,
		}
	}
	return out
}

func Times(percpu bool) ([]TimesStat, error) { return TimesWithContext(context.Background(), percpu) }

func TimesWithContext(ctx context.Context, percpu bool) ([]TimesStat, error) {
	in, err := plat.CPUTimes(percpu)
	if err != nil {
		return nil, err
	}
	return fromPlatTimes(in), nil
}

func Info() ([]InfoStat, error) { return InfoWithContext(context.Background()) }

func InfoWithContext(ctx context.Context) ([]InfoStat, error) {
	in, err := plat.CPUInfo()
	if err != nil {
		return nil, err
	}
	return fromPlatInfo(in), nil
}

func CountsWithContext(ctx context.Context, logical bool) (int, error) {
	return plat.CPUCountsWithContext(ctx, logical)
}
