param([string]$Label)
function Tree($rootPid){
  $all = Get-CimInstance Win32_Process | select ProcessId,ParentProcessId,Name
  $ids=@($rootPid); $grow=$true
  while($grow){$grow=$false; foreach($p in $all){ if(($ids -contains $p.ParentProcessId) -and -not ($ids -contains $p.ProcessId)){$ids+=$p.ProcessId;$grow=$true}}}
  $ids
}
$m = Get-Process traySpike -ea 0 | select -First 1
if(-not $m){ "no main"; return }
$ids = Tree $m.Id
$perf = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process | ? { $ids -contains $_.IDProcess }
$rows = foreach($i in $ids){ $pr=Get-Process -Id $i -ea 0; if($pr){ $pf=$perf|?{$_.IDProcess -eq $i}; [pscustomobject]@{Pid=$i;Name=$pr.ProcessName;PrivWS_MB=[math]::Round($pf.WorkingSetPrivate/1MB,1);Commit_MB=[math]::Round($pr.PrivateMemorySize64/1MB,1);WS_MB=[math]::Round($pr.WorkingSet64/1MB,1)} } }
"== $Label"
$rows | ft -auto | out-string
$c = $rows | ? Pid -ne $m.Id
"main: privWS={0} commit={1}; children={2} privWS={3} commit={4}" -f ($rows|?{$_.Pid -eq $m.Id}).PrivWS_MB, ($rows|?{$_.Pid -eq $m.Id}).Commit_MB, @($c).Count, ($c|measure PrivWS_MB -sum).Sum, ($c|measure Commit_MB -sum).Sum
"webview2 processes system-wide: " + @(Get-Process msedgewebview2 -ea 0).Count
