// MyOS crossos adapter: the crossos build runs the Windows behaviour of this
// package. The OS-specific implementation lives in the platform module
// myos/siloplat (built with `GOOS=myos go build -myoshost=windows`); this file
// only forwards to it. Upstream Windows/unix files are unchanged.

//go:build myos

package disk

import (
	"os"

	plat "myos/siloplat/disk"
)

func GetInfo(path string, metrics bool) (Info, error) {
	pi, err := plat.GetInfo(path, metrics)
	if err != nil {
		return Info{}, err
	}
	return Info{
		Total: pi.Total, Free: pi.Free, Used: pi.Used, Files: pi.Files, Ffree: pi.Ffree,
		FSType: pi.FSType, Major: pi.Major, Minor: pi.Minor, Name: pi.Name,
		Rotational: pi.Rotational, NRRequests: pi.NRRequests,
	}, nil
}

func GetDriveStats(major, minor uint32) (IOStats, error) {
	ps, err := plat.GetDriveStats(major, minor)
	if err != nil {
		return IOStats{}, err
	}
	return IOStats{
		ReadIOs: ps.ReadIOs, ReadMerges: ps.ReadMerges, ReadSectors: ps.ReadSectors, ReadTicks: ps.ReadTicks,
		WriteIOs: ps.WriteIOs, WriteMerges: ps.WriteMerges, WriteSectors: ps.WriteSectors, WriteTicks: ps.WriteTicks,
		CurrentIOs: ps.CurrentIOs, TotalTicks: ps.TotalTicks, ReqTicks: ps.ReqTicks,
		DiscardIOs: ps.DiscardIOs, DiscardMerges: ps.DiscardMerges, DiscardSectors: ps.DiscardSectors, DiscardTicks: ps.DiscardTicks,
		FlushIOs: ps.FlushIOs, FlushTicks: ps.FlushTicks,
	}, nil
}

func SameDisk(disk1, disk2 string) (bool, error) { return plat.SameDisk(disk1, disk2) }

const ODirectPlatform = plat.ODirectPlatform

func OpenFileDirectIO(filePath string, flag int, perm os.FileMode) (*os.File, error) {
	return plat.OpenFileDirectIO(filePath, flag, perm)
}

func DisableDirectIO(f *os.File) error { return plat.DisableDirectIO(f) }

func AlignedBlock(blockSize int) []byte { return plat.AlignedBlock(blockSize) }

func Fdatasync(f *os.File) error { return plat.Fdatasync(f) }

func FadviseDontNeed(f *os.File) error { return plat.FadviseDontNeed(f) }
