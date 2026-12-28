// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import "testing"

// TestValidateHost covers the crossos/host/abi image contract added for the
// GOOS=myos target: crossos loads on every supported host (canonical ABI,
// GOOS=myos); targeted canonical images (GOOS=myos + explicit host) load only
// on that host; native images require matching host/goos; legacy images
// without host/abi records derive them from target.
func TestValidateHost(t *testing.T) {
	cases := []struct {
		name                       string
		target, host, abi, goos    string
		hostOS, hostArch           string
		wantErr                    bool
	}{
		{"crossos on linux", "crossos", "crossos", "canonical", "myos", "linux", "amd64", false},
		{"crossos on windows", "crossos", "crossos", "canonical", "myos", "windows", "amd64", false},
		{"crossos on darwin", "crossos", "crossos", "canonical", "myos", "darwin", "amd64", false},
		{"crossos host windows record", "crossos", "windows", "canonical", "myos", "windows", "amd64", true},
		{"crossos native abi", "crossos", "crossos", "native", "myos", "linux", "amd64", true},
		{"crossos goos windows", "crossos", "crossos", "canonical", "windows", "linux", "amd64", true},
		{"legacy portable", "portable", "", "", "", "windows", "amd64", false},
		{"legacy native", "windows/amd64", "", "", "", "windows", "amd64", false},
		{"targeted canonical on host", "windows/amd64", "windows", "canonical", "myos", "windows", "amd64", false},
		{"targeted canonical wrong host", "windows/amd64", "windows", "canonical", "myos", "linux", "amd64", true},
		{"targeted canonical goos native", "windows/amd64", "windows", "canonical", "windows", "windows", "amd64", true},
		{"native on host", "windows/amd64", "windows", "native", "windows", "windows", "amd64", false},
		{"native goos myos", "windows/amd64", "windows", "native", "myos", "windows", "amd64", true},
		{"native host crossos", "windows/amd64", "crossos", "native", "windows", "windows", "amd64", true},
		{"native abi crossos target", "crossos", "crossos", "native", "windows", "windows", "amd64", true},
		{"arch mismatch", "windows/arm64", "windows", "native", "windows", "windows", "amd64", true},
		{"bad abi mode", "windows/amd64", "windows", "weird", "windows", "windows", "amd64", true},
	}
	for _, c := range cases {
		err := ValidateHost(c.target, c.host, c.abi, c.goos, c.hostOS, c.hostArch)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: ValidateHost(%q,%q,%q,%q on %s/%s) err=%v wantErr=%v",
				c.name, c.target, c.host, c.abi, c.goos, c.hostOS, c.hostArch, err, c.wantErr)
		}
	}
}
