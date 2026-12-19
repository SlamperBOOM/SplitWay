function Invoke-Rounds {
    if ($Suite -ne 'Iperf') {
        $round=0
        $client=$script:stage='Direct'
        Measure-Client $direct
    }
    foreach ($round in 1..$Rounds) {
        $order=if ($round%2) { 'Connect','SplitWay' } else { 'SplitWay','Connect' }
        foreach ($client in $order) {
            $script:stage="$round-$client"
            Log 'connecting'
            if ((Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
            if ($client -eq 'Connect') {
                $script:started=$true
                Invoke-Tool $connector 'start'
            } else {
                $script:owned=$importId
                $null=Invoke-Rpc 'session.connect' @{profileId=$owned}
            }
            $address=Wait-Path $true
            Measure-Client $address
            Stop-Client
        }
    }
}
function Read-Speed($Data,$ServerId) {
    if ($Data.type -ne 'result' -or [int]$Data.server.id -le 0 -or
        !$Data.interface.externalIp -or !$Data.interface.internalIp -or
        [double]$Data.download.bandwidth -le 0 -or [double]$Data.upload.bandwidth -le 0 -or
        $null -eq $Data.ping.latency) { throw 'MISSING_SPEED' }
    if ($ServerId -and $ServerId -ne [int]$Data.server.id) { throw 'SERVER_CHANGED' }
    [pscustomobject]@{
        downMbps=[math]::Round($Data.download.bandwidth / 125000.0,3)
        upMbps=[math]::Round($Data.upload.bandwidth / 125000.0,3)
        pingMs=$Data.ping.latency
    }
}
function Read-Iperf($Data,$Local,$Target,$Streams,$Reverse,$Seconds) {
    if ($Data.error) { throw 'IPERF_ERROR' }
    $links=@($Data.start.connected)
    $sum=$Data.end.sum_received
    if ($links.Count -ne $Streams -or [double]$sum.bits_per_second -le 0 -or
        [double]$sum.seconds -lt ($Seconds - 2) -or $null -eq $Data.start.test_start.reverse) { throw 'MISSING_IPERF' }
    foreach ($link in $links) {
        if ($link.local_host -ne $Local -or $link.remote_host -ne $Target) { throw 'WRONG_PATH' }
    }
    if ([int]$Data.start.test_start.reverse -ne [int]$Reverse) { throw 'DIRECTION' }
    [math]::Round($sum.bits_per_second / 1e6,3)
}
function Get-Summary($Rows) {
    foreach ($group in ($Rows | Group-Object client,metric)) {
        $v=@($group.Group.value | Sort-Object)
        $n=$v.Count
        $i=[int][math]::Floor($n/2)
        $median=if ($n%2) { $v[$i] } else { ($v[$i-1]+$v[$i])/2 }
        [pscustomobject]@{client=$group.Group[0].client;metric=$group.Group[0].metric
            count=$n;min=$v[0];median=$median;max=$v[-1]}
    }
}
