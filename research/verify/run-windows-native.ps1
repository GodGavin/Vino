$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$loader = Join-Path $root 'research\verify\bin\myosmeta.exe'
$images = @(
  'mod8', 'mod30', 'mod31', 'mod32', 'mod14', 'mod33', 'mod35', 'mod36', 'mod37', 'mod38',
  'mod39', 'mod40', 'mod41', 'mod42', 'mod44', 'mod45', 'mod46', 'mod47', 'mod51', 'mod52', 'mod53', 'mod54', 'mod55', 'mod56', 'mod57', 'mod58', 'mod59', 'mod60', 'mod61', 'mod62', 'mod63', 'mod64', 'mod65', 'mod66', 'mod67', 'mod68', 'mod69', 'mod70', 'mod71', 'mod72', 'mod73', 'mod74', 'mod75', 'mod76', 'mod77', 'mod78', 'mod80', 'mod81', 'mod84', 'mod86', 'mod87', 'mod88', 'mod89', 'mod90', 'mod91', 'mod92', 'mod93', 'mod94', 'mod95', 'mod96'
)
$failed = @()
foreach ($m in $images) {
  $img = Join-Path $root "research\proto\build\$m-meta.myx"
  if (-not (Test-Path $img)) {
    Write-Host "missing image: $img"
    exit 1
  }
  Write-Host "=== $m"
  $out = & $loader $img 2>&1
  $rc = $LASTEXITCODE
  $text = ($out | Out-String)
  Write-Host ($text.Trim())
  if ($m -eq 'mod77' -and ($rc -ne 0 -or $text -notmatch 'meta-image-ok' -or $text -notmatch 'module-async-preemption-ok')) {
    # Async-preemption timing check: on a loaded runner the 10ms timer may fire
    # late, so Run() returns 0 and the harness panics (rc=2). Retry once.
    Write-Host "mod77 async preemption window missed on first run (timing sensitive); retrying once"
    $out = & $loader $img 2>&1
    $rc = $LASTEXITCODE
    $text = ($out | Out-String)
    Write-Host ($text.Trim())
  }
  if ($rc -ne 0 -or $text -notmatch 'meta-image-ok') {
    Write-Host "FAIL $m rc=$rc"
    $failed += $m
  } elseif ($m -eq 'mod46' -and $text -notmatch 'module-interface-canonical-ok') {
    Write-Host "FAIL mod46: module interface itab did not use canonical module interface type"
    $failed += $m
  } elseif ($m -eq 'mod53' -and ($text -notmatch 'module-iface-static-itab-ok' -or $text -notmatch 'module-iface-getitab-ok')) {
    Write-Host "FAIL mod53: module-defined interface conversion or getitab failed"
    $failed += $m
  } elseif ($m -eq 'mod54' -and $text -notmatch 'module-impl-host-iface-ok') {
    Write-Host "FAIL mod54: getitab(host interface, module impl) failed"
    $failed += $m
  } elseif ($m -eq 'mod55' -and $text -notmatch 'module-error-iface-ok') {
    Write-Host "FAIL mod55: error interface conversion failed"
    $failed += $m
  } elseif ($m -eq 'mod56' -and $text -notmatch 'module-multi-iface-ok') {
    Write-Host "FAIL mod56: multi-method interface failed"
    $failed += $m
  } elseif ($m -eq 'mod57' -and $text -notmatch 'module-fmt-stringer-ok') {
    Write-Host "FAIL mod57: fmt.Stringer/Sprintf failed"
    $failed += $m
  } elseif ($m -eq 'mod58' -and $text -notmatch 'module-any-iface-assert-ok') {
    Write-Host "FAIL mod58: any->I type assertion failed"
    $failed += $m
  } elseif ($m -eq 'mod59' -and $text -notmatch 'module-type-switch-ok') {
    Write-Host "FAIL mod59: interface type switch failed"
    $failed += $m
  } elseif ($m -eq 'mod60' -and $text -notmatch 'module-assert-panic-ok') {
    Write-Host "FAIL mod60: failed type assertion panic path failed"
    $failed += $m
  } elseif ($m -eq 'mod61' -and $text -notmatch 'module-reflect-fmt-ok') {
    Write-Host "FAIL mod61: host fmt/reflect struct formatting failed"
    $failed += $m
  } elseif ($m -eq 'mod62' -and $text -notmatch 'module-reflect-typename-ok') {
    Write-Host "FAIL mod62: reflect type name failed"
    $failed += $m
  } elseif ($m -eq 'mod63' -and $text -notmatch 'module-reflect-import-ok') {
    Write-Host "FAIL mod63: direct reflect import failed"
    $failed += $m
  } elseif ($m -eq 'mod64' -and $text -notmatch 'module-reflect-fieldnames-ok') {
    Write-Host "FAIL mod64: reflect %+v field names failed"
    $failed += $m
  } elseif ($m -eq 'mod65' -and $text -notmatch 'module-reflect-ptr-slice-ok') {
    Write-Host "FAIL mod65: reflect pointer/slice formatting failed"
    $failed += $m
  } elseif ($m -eq 'mod66' -and $text -notmatch 'module-multi-init-ok') {
    Write-Host "FAIL mod66: multiple init funcs/order failed"
    $failed += $m
  } elseif ($m -eq 'mod67' -and $text -notmatch 'module-multi-package-init-ok') {
    Write-Host "FAIL mod67: multi-package init order failed"
    $failed += $m
  } elseif ($m -eq 'mod68' -and $text -notmatch 'module-stdlib-sort-ok') {
    Write-Host "FAIL mod68: stdlib sort/strings/bytes/strconv failed"
    $failed += $m
  } elseif ($m -eq 'mod69' -and $text -notmatch 'module-sort-slice-callback-ok') {
    Write-Host "FAIL mod69: sort.Slice callback failed"
    $failed += $m
  } elseif ($m -eq 'mod70' -and $text -notmatch 'module-strings-builder-ok') {
    Write-Host "FAIL mod70: strings.Builder methods failed"
    $failed += $m
  } elseif ($m -eq 'mod71' -and $text -notmatch 'module-time-methods-ok') {
    Write-Host "FAIL mod71: time.Time methods failed"
    $failed += $m
  } elseif ($m -eq 'mod72' -and $text -notmatch 'module-heap-gc-root-ok') {
    Write-Host "FAIL mod72: saved *time.Time GC root failed"
    $failed += $m
  } elseif ($m -eq 'mod73' -and $text -notmatch 'module-custom-type-gc-ok') {
    Write-Host "FAIL mod73: custom Node GC scan failed"
    $failed += $m
  } elseif ($m -eq 'mod74' -and $text -notmatch 'module-complex-type-gc-ok') {
    Write-Host "FAIL mod74: complex Holder GC scan failed"
    $failed += $m
  } elseif ($m -eq 'mod75' -and $text -notmatch 'module-file-io-ok') {
    Write-Host "FAIL mod75: os file I/O failed"
    $failed += $m
  } elseif ($m -eq 'mod76' -and $text -notmatch 'module-reflect-value-ok') {
    Write-Host "FAIL mod76: reflect.Value methods failed"
    $failed += $m
  } elseif ($m -eq 'mod77' -and $text -notmatch 'module-async-preemption-ok') {
    # Async-preemption timing check: on a loaded runner the 10ms timer may fire
    # late so the measured window exceeds 100ms. Retry once before failing.
    Write-Host "mod77 async preemption window missed on first run (timing sensitive); retrying once"
    $retryOut = & $loader $img 2>&1
    $retryRc = $LASTEXITCODE
    $retryText = ($retryOut | Out-String)
    Write-Host ($retryText.Trim())
    if ($retryRc -ne 0 -or $retryText -notmatch 'module-async-preemption-ok') {
      Write-Host "FAIL mod77: async preemption failed"
      $failed += $m
    }
  } elseif ($m -eq 'mod78' -and $text -notmatch 'module-concurrent-file-io-ok') {
    Write-Host "FAIL mod78: concurrent file I/O failed"
    $failed += $m
  }
  elseif ($m -eq 'mod80' -and $text -notmatch 'module-stress-file-io-ok') {
    Write-Host "FAIL mod80: stress file I/O failed"
    $failed += $m
  }
  elseif ($m -eq 'mod81' -and $text -notmatch 'module-runtime-features-ok') {
    Write-Host "FAIL mod81: runtime features failed"
    $failed += $m
  }
  elseif ($m -eq 'mod84' -and $text -notmatch 'module-close-race-ok') {
    Write-Host "FAIL mod84: close/error race failed"
    $failed += $m
  }
  elseif ($m -eq 'mod86' -and $text -notmatch 'module-compute-bench-ok') {
    Write-Host "FAIL mod86: compute bench marker missing"
    $failed += $m
  }
  elseif ($m -eq 'mod87' -and $text -notmatch 'module-pipe-close-ok') {
    Write-Host "FAIL mod87: pipe close/unblock failed"
    $failed += $m
  }
  elseif ($m -eq 'mod88' -and $text -notmatch 'module-io-bench-ok') {
    Write-Host "FAIL mod88: file I/O benchmark failed"
    $failed += $m
  }
  elseif ($m -eq 'mod89' -and $text -notmatch 'module-context-sync-ok') {
    Write-Host "FAIL mod89: context/sync/timer failed"
    $failed += $m
  }
  elseif ($m -eq 'mod90' -and $text -notmatch 'module-json-sha-ok') {
    Write-Host "FAIL mod90: json/sha256 failed"
    $failed += $m
  }
  elseif ($m -eq 'mod91' -and $text -notmatch 'module-netpoll-ok') {
    Write-Host "FAIL mod91: tcp loopback failed"
    $failed += $m
  }
  elseif ($m -eq 'mod92' -and $text -notmatch 'module-sort-regexp-ok') {
    Write-Host "FAIL mod92: sort/regexp/atomic failed"
    $failed += $m
  }
  elseif ($m -eq 'mod93' -and $text -notmatch 'module-gzip-ok') {
    Write-Host "FAIL mod93: gzip failed"
    $failed += $m
  }
  elseif ($m -eq 'mod94' -and $text -notmatch 'module-rand-base64-ok') {
    Write-Host "FAIL mod94: crypto/rand/base64 failed"
    $failed += $m
  }
  elseif ($m -eq 'mod95' -and $text -notmatch 'module-output-ok') {
    Write-Host "FAIL mod95: module output failed"
    $failed += $m
  }
  elseif ($m -eq 'mod96' -and $text -notmatch 'module-exit-intercepted-ok') {
    Write-Host "FAIL mod96: module os.Exit was not intercepted"
    $failed += $m
  }
}
if ($failed.Count -gt 0) {
  Write-Host ("FAILED: " + ($failed -join ','))
  exit 1
}
Write-Host "=== hot-update"
$env:MYOS_TEST = '1'
$env:MYOS_ROUTE_TEST = '1'
$env:MYOS_UNLOAD_TEST = '1'
$env:MYOS_IMAGES = (Join-Path $root 'research/proto/build/mod79a-meta.myx') + ',' + (Join-Path $root 'research/proto/build/mod79b-meta.myx')
$hot = & $loader 2>&1
$hotrc = $LASTEXITCODE
$hottext = ($hot | Out-String)
Write-Host ($hottext.Trim())
if ($hotrc -ne 0 -or $hottext -notmatch 'module-hot-update-ok' -or $hottext -notmatch 'hot-busy-ok' -or $hottext -notmatch 'hot-retire-ok' -or $hottext -notmatch 'module-route-table-ok' -or $hottext -notmatch 'module-physical-unload-ok' -or $hottext -notmatch 'hot-gen2-after-unload=2') {
  Write-Host 'FAIL hot-update'
  exit 1
}
Remove-Item Env:MYOS_IMAGES
Remove-Item Env:MYOS_ROUTE_TEST
Remove-Item Env:MYOS_UNLOAD_TEST
Write-Host "=== cross-gen-type-itab"
$env:MYOS_TEST = '1'
$env:MYOS_IMAGES = (Join-Path $root 'research/proto/build/mod85a-meta.myx') + ',' + (Join-Path $root 'research/proto/build/mod85b-meta.myx')
$genOut = & $loader 2>&1
$genRc = $LASTEXITCODE
$genText = ($genOut | Out-String)
Write-Host ($genText.Trim())
$t1 = if ($genText -match 'hot-gen1-type=(\d+)') { $Matches[1] } else { '' }
$t2 = if ($genText -match 'hot-gen2-type=(\d+)') { $Matches[1] } else { '' }
$i1 = if ($genText -match 'hot-gen1-itab=(\d+)') { $Matches[1] } else { '' }
$i2 = if ($genText -match 'hot-gen2-itab=(\d+)') { $Matches[1] } else { '' }
if ($genRc -ne 0 -or $t1 -eq '' -or $t1 -ne $t2 -or $i1 -eq '' -or $i1 -ne $i2) {
  Write-Host "FAIL cross-gen-type-itab t1=$t1 t2=$t2 i1=$i1 i2=$i2"
  exit 1
}
Write-Host "cross-gen-type-itab-ok"
Remove-Item Env:MYOS_IMAGES
Write-Host "=== windows-cancel-selftest"
$env:MYOS_TEST = '1'
$env:MYOS_WINDOWS_CANCEL_TEST = '1'
$winCancelOut = & $loader (Join-Path $root 'research/proto/build/mod8-meta.myx') 2>&1
$winCancelRc = $LASTEXITCODE
$winCancelText = ($winCancelOut | Out-String)
Write-Host ($winCancelText.Trim())
Remove-Item Env:MYOS_WINDOWS_CANCEL_TEST
if ($winCancelRc -ne 0 -or $winCancelText -notmatch 'myos-windows-cancel-ok') {
  Write-Host 'FAIL windows-cancel-selftest'
  exit 1
}
Write-Host "=== unload-refuse"
$env:MYOS_TEST = '1'
$env:MYOS_UNLOAD_REFUSE_TEST = '1'
$refuseOut = & $loader (Join-Path $root 'research/proto/build/mod79a-meta.myx') 2>&1
$refuseRc = $LASTEXITCODE
$refuseText = ($refuseOut | Out-String)
Write-Host ($refuseText.Trim())
Remove-Item Env:MYOS_UNLOAD_REFUSE_TEST
if ($refuseRc -ne 0 -or $refuseText -notmatch 'module-unload-refused-ok') {
  Write-Host 'FAIL unload-refuse'
  exit 1
}
Write-Host "=== typed-unload"
$env:MYOS_TEST = '1'
$env:MYOS_UNLOAD_TYPED_TEST = '1'
foreach ($m in @('mod8','mod53','mod60','mod84','mod90')) {
  $typedOk = $false
  foreach ($typedAttempt in 1..3) {
    $typedOut = & $loader (Join-Path $root "research/proto/build/$m-meta.myx") 2>&1
    $typedRc = $LASTEXITCODE
    $typedText = ($typedOut | Out-String)
    Write-Host ($typedText.Trim())
    if ($typedRc -eq 0 -and $typedText -match 'module-typed-unload-ok') {
      $typedOk = $true
      break
    }
    # Transient refusal: a module-created goroutine can still be exiting
    # between wg.Done() and goexit, so its stack still holds module PCs for a
    # moment. Retry a couple of times before failing.
    Write-Host "typed-unload $m did not complete on attempt $typedAttempt (rc=$typedRc); retrying"
    Start-Sleep -Milliseconds 200
  }
  if (-not $typedOk) {
    Write-Host "FAIL typed-unload $m"
    exit 1
  }
}
Write-Host "=== bad-manifest"
$env:MYOS_TEST = '1'
$badManifest = [System.IO.Path]::GetTempFileName()
Set-Content -Path $badManifest -Value '{"version":99,"entries":[]}' -Encoding ASCII
$env:MYOS_MANIFEST = $badManifest
$badOut = & $loader (Join-Path $root 'research/proto/build/mod8-meta.myx') 2>&1
$badRc = $LASTEXITCODE
$badText = ($badOut | Out-String)
Write-Host ($badText.Trim())
Remove-Item Env:MYOS_MANIFEST
Remove-Item -Force $badManifest
if ($badRc -eq 0 -or $badText -notmatch 'unsupported MyOS manifest version 99') {
  Write-Host 'FAIL bad-manifest'
  exit 1
}
Write-Host "=== bad-abidigest"
$env:MYOS_TEST = '1'
$badABI = [System.IO.Path]::GetTempFileName()
Set-Content -Path $badABI -Value '{"version":1,"abi_digest":"deadbeef","entries":[]}' -Encoding ASCII
$env:MYOS_MANIFEST = $badABI
$badAOut = & $loader (Join-Path $root 'research/proto/build/mod8-meta.myx') 2>&1
$badARc = $LASTEXITCODE
$badAText = ($badAOut | Out-String)
Write-Host ($badAText.Trim())
Remove-Item Env:MYOS_MANIFEST
Remove-Item -Force $badABI
if ($badARc -eq 0 -or $badAText -notmatch 'manifest ABI digest mismatch') {
  Write-Host 'FAIL bad-abidigest'
  exit 1
}
Write-Host "=== bad-buildid"
$env:MYOS_TEST = '1'
$badBuildID = [System.IO.Path]::GetTempFileName()
Set-Content -Path $badBuildID -Value '{"version":1,"build_id":"deadbeef/cafebabe","entries":[]}' -Encoding ASCII
$env:MYOS_MANIFEST = $badBuildID
$badBidOut = & $loader (Join-Path $root 'research/proto/build/mod8-meta.myx') 2>&1
$badBidRc = $LASTEXITCODE
$badBidText = ($badBidOut | Out-String)
Write-Host ($badBidText.Trim())
Remove-Item Env:MYOS_MANIFEST
Remove-Item -Force $badBuildID
if ($badBidRc -eq 0 -or $badBidText -notmatch 'manifest build ID deadbeef/cafebabe does not match host') {
  Write-Host 'FAIL bad-buildid'
  exit 1
}
Write-Host "=== bad-abi-sig"
$env:MYOS_TEST = '1'
$env:MYOS_BAD_SIG = 'runtime.makeslice'
$sigOut = & $loader (Join-Path $root 'research/proto/build/mod8-meta.myx') 2>&1
$sigRc = $LASTEXITCODE
$sigText = ($sigOut | Out-String)
Write-Host ($sigText.Trim())
Remove-Item Env:MYOS_BAD_SIG
if ($sigRc -eq 0 -or $sigText -notmatch 'ABI signature mismatch for runtime\.makeslice') {
  Write-Host 'FAIL bad-abi-sig'
  exit 1
}
Write-Host "=== abi-mismatch"
$env:MYOS_TEST = '1'
$abiOut = & $loader (Join-Path $root 'research/proto/build/mod14-abi-bad.myx') 2>&1
$abiRc = $LASTEXITCODE
$abiText = ($abiOut | Out-String)
Write-Host ($abiText.Trim())
if ($abiRc -eq 0 -or $abiText -notmatch 'ABI mismatch: image go1\.25\.0/amd64 host go1\.27\.5/amd64') {
  Write-Host 'FAIL abi-mismatch'
  exit 1
}
Write-Host "=== dynamic-load"
$env:MYOS_TEST = '1'
$env:MYOS_DYNAMIC_LOAD = '1'
$env:MYOS_IMAGES = (Join-Path $root 'research/proto/build/mod79a-meta.myx') + ',' + (Join-Path $root 'research/proto/build/mod79b-meta.myx')
$dyn = & $loader 2>&1
$dynrc = $LASTEXITCODE
$dyntext = ($dyn | Out-String)
Write-Host ($dyntext.Trim())
if ($dynrc -ne 0 -or $dyntext -notmatch 'dynamic-gen1=1' -or $dyntext -notmatch 'module-hot-update-ok') {
  Write-Host 'FAIL dynamic-load'
  exit 1
}
Remove-Item Env:MYOS_DYNAMIC_LOAD
Remove-Item Env:MYOS_IMAGES
Write-Host "=== target-windows"
$env:MYOS_TEST = '1'
$targetOut = & $loader (Join-Path $root 'research/proto/build/mod14-win-meta.myx') 2>&1
$targetRc = $LASTEXITCODE
$targetText = ($targetOut | Out-String)
Write-Host ($targetText.Trim())
if ($targetRc -ne 0 -or $targetText -notmatch 'meta-image-ok') {
  Write-Host 'FAIL target-windows'
  exit 1
}
Write-Host "=== os-specific-windows"
$env:MYOS_TEST = '1'
$osOut = & $loader (Join-Path $root 'research/proto/build/mod82-win-target-meta.myx') 2>&1
$osRc = $LASTEXITCODE
$osText = ($osOut | Out-String)
Write-Host ($osText.Trim())
if ($osRc -ne 0 -or $osText -notmatch 'Run\(\)=2' -or $osText -notmatch 'meta-image-ok') {
  Write-Host 'FAIL os-specific-windows'
  exit 1
}
Write-Host "=== target-mismatch-linux"
$targetOut = & $loader (Join-Path $root 'research/proto/build/mod14-linux-target-meta.myx') 2>&1
$targetRc = $LASTEXITCODE
$targetText = ($targetOut | Out-String)
Write-Host ($targetText.Trim())
if ($targetRc -eq 0 -or $targetText -notmatch 'target mismatch: linux/amd64') {
  Write-Host 'FAIL target-mismatch-linux'
  exit 1
}
Write-Host "=== module-ctl-demo (5 repeats)"
foreach ($rep in 1..5) {
  $ctlOut = & $loader ctl (Join-Path $root 'research/verify/module-ctl-demo.txt') 2>&1
  $ctlRc = $LASTEXITCODE
  $ctlText = ($ctlOut | Out-String)
  if ($rep -eq 1) { Write-Host ($ctlText.Trim()) }
  $ctlChecks = @(
    'run gen 2: myos/mod79.Run\(\) = 2',
    'error: generation busy',
    'error: unload refused: module still has references',
    'run gen 1: myos/mod79.Run\(\) = 1',
    'unload gen 2: ok \(mapping released\)',
    'run route api -> gen 3: myos/mod79.Run\(\) = 2',
    'run route admin -> gen 4: myos/mod79.Run\(\) = 1',
    'route api rolled back -> gen 3',
    'acquire route api: gen 3 refs=1',
    'release route api: gen 3 refs=0'
  )
  foreach ($pat in $ctlChecks) {
    if ($ctlText -notmatch $pat) { Write-Host "FAIL module-ctl-demo (rep $rep) missing: $pat"; exit 1 }
  }
  $t5 = if ($ctlText -match 'call gen 5 myos/mod85\.Type\(0,0\) = (\d+)') { $Matches[1] } else { '' }
  $t6 = if ($ctlText -match 'call gen 6 myos/mod85\.Type\(0,0\) = (\d+)') { $Matches[1] } else { '' }
  $i5 = if ($ctlText -match 'call gen 5 myos/mod85\.Itab\(0,0\) = (\d+)') { $Matches[1] } else { '' }
  $i6 = if ($ctlText -match 'call gen 6 myos/mod85\.Itab\(0,0\) = (\d+)') { $Matches[1] } else { '' }
  if ($ctlRc -ne 0 -or $t5 -eq '' -or $t5 -ne $t6 -or $i5 -eq '' -or $i5 -ne $i6) {
    Write-Host "FAIL module-ctl-demo (rep $rep) type/itab t5=$t5 t6=$t6 i5=$i5 i6=$i6"
    exit 1
  }
}
Write-Host 'module-ctl-demo-ok'
Write-Host "=== live-demo"
$liveOut = & $loader live 100 8 2>&1
$liveRc = $LASTEXITCODE
$liveText = ($liveOut | Out-String)
Write-Host ($liveText.Trim())
foreach ($pat in @('live-demo-ok ticks=8', 'hot-update: gen 3 -> route api: new=1 rollback=2 new-again=1', 'unload gen 2: ok (mapping released)', 'retire gen 1 while refs=1 -> generation busy')) {
  if ($liveText -notmatch [regex]::Escape($pat)) { Write-Host "FAIL live-demo missing: $pat"; exit 1 }
}
if ($liveRc -ne 0) { Write-Host "FAIL live-demo rc=$liveRc"; exit 1 }
Write-Host 'live-demo-ok'

foreach ($v in @('MYOS_TEST','MYOS_BENCH','MYOS_IMAGES','MYOS_IMAGE','MYOS_DYNAMIC_LOAD','MYOS_UNLOAD_TYPED_TEST','MYOS_UNLOAD_REFUSE_TEST','MYOS_ROUTE_TEST','MYOS_UNLOAD_TEST','MYOS_BAD_SIG','MYOS_WINDOWS_CANCEL_TEST','MYOS_URING_CANCEL_TEST','MYOS_URING_READ_CANCEL_TEST','MYOS_URING_FILE_CANCEL_TEST')) {
  Remove-Item "Env:$v" -ErrorAction SilentlyContinue
}
Write-Host "=== module-output-and-faults (ctl)"
$ofOut = & $loader ctl (Join-Path $root 'research/verify/module-ctl-output-demo.txt') 2>&1
$ofRc = $LASTEXITCODE
$ofText = ($ofOut | Out-String)
Write-Host ($ofText.Trim())
foreach ($pat in @(
  '[gen 1 output] module-output-line stdout',
  '[gen 1 output] module-output-line stderr',
  'module-output-line log',
  'run gen 1: myos/mod95.Run() = 42',
  '[gen 2 output] before-exit-line',
  'error: module requested exit (code 7): ignored, host keeps running',
  '[gen 3 output] before-panic-line',
  'error: module panic: mod97 boom'
)) {
  if ($ofText -notmatch [regex]::Escape($pat)) { Write-Host "FAIL module-output-and-faults missing: $pat"; exit 1 }
}
foreach ($bad in @('after-exit-line', 'after-panic-line')) {
  if ($ofText -match $bad) { Write-Host "FAIL module-output-and-faults: module continued after $bad"; exit 1 }
}
if ($ofRc -ne 0) { Write-Host "FAIL module-output-and-faults rc=$ofRc"; exit 1 }
Write-Host 'module-output-and-faults-ok'

Write-Host "=== host-stays-alive (default mode, piped commands)"
$saImage = Join-Path $root 'research\proto\build\mod79a-meta.myx'
$saOut = ('list', 'run', 'run', 'quit') | & $loader $saImage 2>&1
$saRc = $LASTEXITCODE
$saText = ($saOut | Out-String)
Write-Host ($saText.Trim())
foreach ($pat in @('meta-image-ok', 'host stays alive with gen 1 (myos/mod79.Run) loaded', 'run gen 1: myos/mod79.Run() = 1')) {
  if ($saText -notmatch [regex]::Escape($pat)) { Write-Host "FAIL host-stays-alive missing: $pat"; exit 1 }
}
if (([regex]::Matches($saText, 'run gen 1: myos/mod79\.Run\(\) = 1')).Count -ne 2) {
  Write-Host 'FAIL host-stays-alive: expected two run results (module runs again after finishing)'
  exit 1
}
if ($saRc -ne 0) { Write-Host "FAIL host-stays-alive rc=$saRc"; exit 1 }
$saExImage = Join-Path $root 'research\proto\build\mod96-meta.myx'
$saExOut = ('list', 'quit') | & $loader $saExImage 2>&1
$saExRc = $LASTEXITCODE
$saExText = ($saExOut | Out-String)
Write-Host ($saExText.Trim())
foreach ($pat in @('module-exit-intercepted-ok', 'meta-image-ok', 'host stays alive with gen 1 (myos/mod96.Run) loaded')) {
  if ($saExText -notmatch [regex]::Escape($pat)) { Write-Host "FAIL host-stays-alive-after-exit missing: $pat"; exit 1 }
}
if ($saExRc -ne 0) { Write-Host "FAIL host-stays-alive-after-exit rc=$saExRc"; exit 1 }
Write-Host 'host-stays-alive-ok'

Write-Host "=== http-serve-selftest"
Push-Location $root
try {
  $hsOut = & $loader serve-selftest 2>&1
  $hsRc = $LASTEXITCODE
  $hsText = ($hsOut | Out-String)
  Write-Host ($hsText.Trim())
} finally {
  Pop-Location
}
foreach ($pat in @(
  'myos http serve listening on http://127.0.0.1:',
  'selftest: host alive with zero modules',
  '[gen 3 output] module-output-line stdout',
  '[http] GET /api/run -> 500',
  'selftest: module os.Exit(7) is ignored; host stays alive',
  'http serve stopped: host exited by itself (quit)',
  'module-http-serve-ok'
)) {
  if ($hsText -notmatch [regex]::Escape($pat)) { Write-Host "FAIL http-serve-selftest missing: $pat"; exit 1 }
}
if ($hsText -match 'after-exit-line' -or $hsText -match 'after-panic-line') {
  Write-Host 'FAIL http-serve-selftest: module continued after os.Exit/panic'
  exit 1
}
if ($hsRc -ne 0) { Write-Host "FAIL http-serve-selftest rc=$hsRc"; exit 1 }
Write-Host 'http-serve-selftest-ok'

Write-Host "=== http-serve (real process)"
$servePort = Get-Random -Minimum 18000 -Maximum 28000
$serveLog = Join-Path $root 'research\verify\tmp\http-serve.log'
New-Item -ItemType Directory -Force -Path (Split-Path $serveLog) | Out-Null
$psi = New-Object System.Diagnostics.ProcessStartInfo
$psi.FileName = $loader
$psi.Arguments = 'serve'
$psi.WorkingDirectory = $root
$psi.UseShellExecute = $false
$psi.RedirectStandardOutput = $true
$psi.RedirectStandardError = $true
$psi.Environment['MYOS_SERVE_ADDR'] = "127.0.0.1:$servePort"
$proc = [System.Diagnostics.Process]::Start($psi)
$base = "http://127.0.0.1:$servePort"
$ready = $false
$st = $null
foreach ($i in 1..100) {
  try {
    $st = Invoke-RestMethod -Uri "$base/api/status" -TimeoutSec 2
    $ready = $true
    break
  } catch {
    if ($proc.HasExited) { break }
    Start-Sleep -Milliseconds 250
  }
}
if (-not $ready) {
  Write-Host 'FAIL http-serve: server did not start'
  if (-not $proc.HasExited) { $proc.Kill() }
  exit 1
}
if ($st.current -ne 0) { Write-Host "FAIL http-serve: expected current=0 with zero modules, got $($st.current)"; $proc.Kill(); exit 1 }
$run0 = Invoke-RestMethod -Uri "$base/api/run" -SkipHttpErrorCheck
Write-Host ("serve run(empty): " + ($run0 | ConvertTo-Json -Compress))
$upd = Invoke-RestMethod -Method Post -Uri "$base/admin/update?path=research%2Fproto%2Fbuild%2Fmod79a-meta.myx"
Write-Host ("serve update: " + ($upd | ConvertTo-Json -Compress))
$run1 = Invoke-RestMethod -Uri "$base/api/run"
Write-Host ("serve run(gen1): " + ($run1 | ConvertTo-Json -Compress))
$ld = Invoke-RestMethod -Method Post -Uri "$base/admin/load?path=research%2Fproto%2Fbuild%2Fmod95-meta.myx"
Write-Host ("serve load mod95: " + ($ld | ConvertTo-Json -Compress))
$act = Invoke-RestMethod -Method Post -Uri "$base/admin/activate?gen=2"
Write-Host ("serve activate 2: " + ($act | ConvertTo-Json -Compress))
$run2 = Invoke-RestMethod -Uri "$base/api/run"
Write-Host ("serve run(gen2): " + ($run2 | ConvertTo-Json -Compress))
$quit = Invoke-RestMethod -Method Post -Uri "$base/admin/quit"
Write-Host ("serve quit: " + ($quit | ConvertTo-Json -Compress))
$exited = $proc.WaitForExit(15000)
if (-not $exited) {
  Write-Host 'FAIL http-serve: host did not exit after /admin/quit'
  $proc.Kill()
  exit 1
}
$serveOut = $proc.StandardOutput.ReadToEnd() + $proc.StandardError.ReadToEnd()
if ($proc.ExitCode -ne 0) { Write-Host "FAIL http-serve: exit code $($proc.ExitCode)"; Write-Host $serveOut; exit 1 }
if ($run1.result -ne 1) { Write-Host "FAIL http-serve: gen1 result $($run1.result)"; exit 1 }
if ($run2.result -ne 42) { Write-Host "FAIL http-serve: gen2 result $($run2.result)"; exit 1 }
if ($run2.output -notmatch 'module-output-line stdout') { Write-Host 'FAIL http-serve: module output missing from /api/run'; exit 1 }
if ($serveOut -notmatch 'http serve stopped: host exited by itself \(quit\)') { Write-Host 'FAIL http-serve log: host did not exit by itself'; Write-Host $serveOut; exit 1 }
if ($run0.error -notmatch 'no module loaded') { Write-Host "FAIL http-serve: empty run error $($run0.error)"; exit 1 }
Write-Host 'http-serve-ok'
Write-Host 'all windows-native tests passed'

