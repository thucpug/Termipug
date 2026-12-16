# Measures launch-to-first-paint, exe size and memory (exe + its WebView2 processes).
param([string]$Exe = "$PSScriptRoot/../build/bin/Termipug.exe", [int]$Runs = 5)
$mark = Join-Path ([IO.Path]::GetTempPath()) "termipug-bench.txt"
$env:TERMIPUG_BENCH = $mark
function Get-Tree([int]$Root) {
  $all = Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId
  $ids = @($Root); $next = @($Root)
  while ($next) { $next = @($all | Where-Object { $_.ParentProcessId -in $next -and $_.ProcessId -notin $ids } | ForEach-Object { [int]$_.ProcessId }); $ids += $next }
  $ids
}
"Exe: {0:N1} MB" -f ((Get-Item $Exe).Length / 1MB)
1..$Runs | ForEach-Object {
  if (Test-Path $mark) { Remove-Item $mark }
  $t0 = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
  $p = Start-Process $Exe -PassThru
  while (-not (Test-Path $mark) -and ([DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds() - $t0) -lt 20000) { Start-Sleep -Milliseconds 5 }
  Start-Sleep -Milliseconds 50
  $ms = if (Test-Path $mark) { [long](Get-Content $mark) - $t0 } else { "timeout" }
  Start-Sleep -Seconds 4
  $tree = Get-Tree $p.Id
  $procs = Get-Process -Id $tree -ErrorAction Ignore
  $priv = ($procs | Measure-Object PrivateMemorySize64 -Sum).Sum / 1MB
  $perf = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process | Where-Object { $_.IDProcess -in $tree }
  $pws = ($perf | Measure-Object WorkingSetPrivate -Sum).Sum / 1MB
  "Run {0}: first paint {1} ms, private working set {2:N0} MB, committed {3:N0} MB, {4} processes" -f $_, $ms, $pws, $priv, $tree.Count
  Stop-Process -Id $p.Id -Confirm:$false
  Start-Sleep -Milliseconds 800
}
