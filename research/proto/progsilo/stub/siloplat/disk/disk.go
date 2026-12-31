// Package disk is the compile-time API of the platform module myos/siloplat/disk
// (the Windows implementation moved verbatim from silo's internal/disk). The
// stub bodies are never linked into the crossos image: myos/siloplat is an
// external module of the application, so the calls bind to the loaded platform
// module's exported symbols at load time. Struct layouts mirror the platform
// module exactly (ABI).
package disk

import "os"

type Info struct {
	Total      uint64
	Free       uint64
	Used       uint64
	Files      uint64
	Ffree      uint64
	FSType     string
	Major      uint32
	Minor      uint32
	Name       string
	Rotational *bool
	NRRequests uint64
}

type IOStats struct {
	ReadIOs        uint64
	ReadMerges     uint64
	ReadSectors    uint64
	ReadTicks      uint64
	WriteIOs       uint64
	WriteMerges    uint64
	WriteSectors   uint64
	WriteTicks     uint64
	CurrentIOs     uint64
	TotalTicks     uint64
	ReqTicks       uint64
	DiscardIOs     uint64
	DiscardMerges  uint64
	DiscardSectors uint64
	DiscardTicks   uint64
	FlushIOs       uint64
	FlushTicks     uint64
}

const ODirectPlatform = false

func GetInfo(path string, metrics bool) (Info, error)                { return Info{}, nil }
func GetDriveStats(major, minor uint32) (IOStats, error)             { return IOStats{}, nil }
func SameDisk(disk1, disk2 string) (bool, error)                    { return false, nil }
func IsRootDisk(diskPath, rootDisk string) (bool, error)            { return false, nil }
func OpenFileDirectIO(filePath string, flag int, perm os.FileMode) (*os.File, error) { return nil, nil }
func DisableDirectIO(f *os.File) error                              { return nil }
func AlignedBlock(blockSize int) []byte                             { return nil }
func Fdatasync(f *os.File) error                                    { return nil }
func FadviseDontNeed(f *os.File) error                              { return nil }
