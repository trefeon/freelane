# Lab-only hosts toggle for freebuff MITM (run ELEVATED).
$hosts = "$env:SystemRoot\System32\drivers\etc\hosts"
$mark = "fb-mitm"
if ($args[0] -eq "on") {
  Copy-Item $hosts "$hosts.fb-bak" -Force
  $cur = Get-Content $hosts
  if ($cur -notmatch "127\.0\.0\.1\s+freebuff\.com") {
    Add-Content $hosts ""
    Add-Content $hosts "127.0.0.1 freebuff.com  # $mark"
  }
  netsh interface portproxy add v4tov4 listenport=443 listenaddress=127.0.0.1 connectport=8444 connectaddress=127.0.0.1 | Out-Null
  Write-Output "hosts+portproxy ON"
} elseif ($args[0] -eq "off") {
  (Get-Content $hosts) | Where-Object { $_ -notmatch "# $mark" } | Set-Content $hosts
  netsh interface portproxy delete v4tov4 listenport=443 listenaddress=127.0.0.1 | Out-Null
  Write-Output "hosts+portproxy OFF"
}
ipconfig /flushdns | Out-Null
