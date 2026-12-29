// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"sort"
)

// ImageDep is one module dependency declared in an image (record 16).
// Host is "crossos" (default) or a specific OS the dependency is built for.
type ImageDep struct {
	Module string
	Host   string
	SHA    string // optional image sha256 pin (not implemented yet: fail closed)
}

// DepCandidate is an already loaded module that may satisfy dependencies of a
// module being loaded. Exports maps the module's exported symbol names to
// their relocated host addresses; ABI carries the symbol ABI (1 for functions,
// 0 for data/types).
type DepCandidate struct {
	Module  string
	Host    string
	SHA     string // image sha256 (hex) of the loaded module image
	Exports map[string]HostExport
	ABI     map[string]uint32
	Ref     any
}

func depHostCompatible(declared, cand, hostOS string) bool {
	if declared == "" || declared == "crossos" {
		return cand == "crossos" || cand == hostOS
	}
	return cand == declared || cand == "crossos"
}

func depHostScore(declared, cand, hostOS string) int {
	if declared == "" || declared == "crossos" {
		switch cand {
		case "crossos":
			return 3
		case hostOS:
			return 2
		}
		return 0
	}
	switch cand {
	case declared:
		return 3
	case "crossos":
		return 2
	case hostOS:
		return 1
	}
	return 0
}

// ResolveDeps selects already loaded modules for a module's declared
// dependencies, merges their export tables (used to resolve the module's
// cross-module imports) and returns console display lines. It is fail-closed:
//   - a dependency declared for another host is rejected on this host;
//   - a missing dependency is an error (dependencies are loaded first, never
//     auto-guessed);
//   - two dependencies exporting the same name at different addresses conflict;
//   - sha256 pinning is rejected until implemented.
func ResolveDeps(deps []ImageDep, hostOS, hostArch string, cands []DepCandidate) (map[string]HostExport, []any, []string, error) {
	exports := map[string]HostExport{}
	owner := map[string]string{}
	var refs []any
	var lines []string
	for _, d := range deps {
		if d.Module == "" {
			return nil, nil, nil, fmt.Errorf("dependency with empty module name")
		}
		declared := d.Host
		if declared == "" {
			declared = "crossos"
		}
		if declared != "crossos" && declared != hostOS {
			return nil, nil, nil, fmt.Errorf("dependency %s requires host=%s, this host=%s/%s", d.Module, declared, hostOS, hostArch)
		}
		best := -1
		bestScore := -1
		var incompatible []string
		var shaMismatch []string
		for i := range cands {
			c := &cands[i]
			if c.Module != d.Module {
				continue
			}
			ch := c.Host
			if ch == "" {
				ch = "crossos"
			}
			if !depHostCompatible(declared, ch, hostOS) {
				incompatible = append(incompatible, ch)
				continue
			}
			if d.SHA != "" && c.SHA != d.SHA {
				shaMismatch = append(shaMismatch, c.SHA)
				continue
			}
			if sc := depHostScore(declared, ch, hostOS); sc >= bestScore {
				best = i
				bestScore = sc
			}
		}
		if best < 0 {
			if len(shaMismatch) > 0 {
				sort.Strings(shaMismatch)
				return nil, nil, nil, fmt.Errorf("dependency %s: image sha256 mismatch (want %s, loaded %v)", d.Module, d.SHA, shaMismatch)
			}
			if len(incompatible) > 0 {
				sort.Strings(incompatible)
				return nil, nil, nil, fmt.Errorf("dependency %s: loaded module host incompatible (%v; requires host=%s, this host=%s/%s)", d.Module, incompatible, declared, hostOS, hostArch)
			}
			return nil, nil, nil, fmt.Errorf("missing dependency: %s (host=%s); load it first", d.Module, declared)
		}
		c := &cands[best]
		ch := c.Host
		if ch == "" {
			ch = "crossos"
		}
		for name, exp := range c.Exports {
			if prev, ok := exports[name]; ok {
				if prev.Addr != exp.Addr {
					return nil, nil, nil, fmt.Errorf("dependency export conflict: %s provided by both %s and %s", name, owner[name], c.Module)
				}
				continue
			}
			exports[name] = exp
			owner[name] = c.Module
		}
		refs = append(refs, c.Ref)
		lines = append(lines, fmt.Sprintf("%s  host=%s  ->  resolved: loaded module (host=%s)", d.Module, declared, ch))
	}
	return exports, refs, lines, nil
}
