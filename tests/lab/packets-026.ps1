# Windows PowerShell 5.1. Parse the guest's little-endian pktmon pcapng.
# Only counts leave the VM. Never save packet data, names or addresses.
function New-Counts026 {
    return @{
        frames=0; unknown=0; physicalProtected=0; physicalDirect=0; tunProtected=0
        protectedDNS4=0; protectedDNS6=0; directDNS4=0; directDNS6=0
        baselineDNS=0; beforeDNS=0; outageDNS=0; afterDNS=0
    }
}

function Measure-Trace026([byte[]]$Bytes, $Net) {
    $counts = New-Counts026
    $links = @{}
    $names = @{}
    foreach ($phase in 'baseline','before','outage','after') {
        $names["d-$phase-$($Net.token)"] = "$($phase)DNS"
        $names["p-$phase-$($Net.token)"] = 'protected'
    }
    for ($i=0; $i -lt $Bytes.Length; $i+=$length) {
        if ($i+12 -gt $Bytes.Length) { throw 'TRUNCATED_BLOCK' }
        $type = [BitConverter]::ToUInt32($Bytes,$i)
        $length = [BitConverter]::ToUInt32($Bytes,$i+4)
        if ($length -lt 12 -or ($length % 4) -or $length -gt $Bytes.Length-$i -or
            [BitConverter]::ToUInt32($Bytes,$i+$length-4) -ne $length) { throw 'PCAP_BLOCK' }
        if ($type -eq 0x0A0D0D0A) {
            if ($length -lt 28 -or [BitConverter]::ToUInt32($Bytes,$i+8) -ne 0x1A2B3C4D) { throw 'PCAP_SECTION' }
            $links = @{}
        }
        if ($type -eq 1 -and $length -ge 20) { $links[$links.Count] = [BitConverter]::ToUInt16($Bytes,$i+8) }
        if ($type -ne 6) { continue }
        if ($length -lt 32) { throw 'PCAP_RECORD' }
        $counts.frames++
        $link = $links[[int][BitConverter]::ToUInt32($Bytes,$i+8)]
        $cap = [BitConverter]::ToUInt32($Bytes,$i+20)
        if ($cap -gt $length-32) { throw 'PCAP_LENGTH' }
        if ($cap -lt 20 -or $link -notin 1,101,228,229) { continue }
        $p = $i+28
        $end = $p+$cap
        $byMac = $false
        if ($link -eq 1) {
            $byMac = $Net.mac.ContainsKey([BitConverter]::ToString($Bytes,$p+6,6))
            $ether = 256*[int]$Bytes[$p+12]+$Bytes[$p+13]
            $p += 14
            while ($ether -in 0x8100,0x88A8 -and $p+4 -le $end) {
                $ether = 256*[int]$Bytes[$p+2]+$Bytes[$p+3]
                $p += 4
            }
            if ($ether -notin 0x0800,0x86dd) { continue }
        }
        if ($p+20 -gt $end) { continue }
        $family = $Bytes[$p] -shr 4
        if ($family -eq 6) {
            if ($p+40 -gt $end) { continue }
            $src = [Net.IPAddress]::new([byte[]]$Bytes[($p+8)..($p+23)]).ToString()
            $dst = [Net.IPAddress]::new([byte[]]$Bytes[($p+24)..($p+39)]).ToString()
            $proto = $Bytes[$p+6]
            $offset = $p+40
        } elseif ($family -eq 4) {
            $src = $Bytes[($p+12)..($p+15)] -join '.'
            $dst = $Bytes[($p+16)..($p+19)] -join '.'
            $proto = $Bytes[$p+9]
            $offset = $p + 4*($Bytes[$p] -band 15)
            if ($offset -lt $p+20 -or ($Bytes[$p+6] -band 31) -or $Bytes[$p+7]) { continue }
        } else { continue }
        $physical = $byMac -or $Net.physical.ContainsKey($src)
        $tunnel = $Net.tunnel.ContainsKey($src)
        # Count every protected IPv6 packet, including fragments and retransmits.
        if ($dst -eq $Net.protectedIP) {
            if ($physical) { $counts.physicalProtected++ }
            elseif ($tunnel) { $counts.tunProtected++ }
            else { $counts.unknown++ }
        }
        if (!$physical -and $tunnel) { continue }
        while ($family -eq 6 -and $proto -in 0,43,44,60 -and $offset+8 -le $end) {
            if ($proto -eq 44 -and ($Bytes[$offset+2] -or ($Bytes[$offset+3] -band 248))) { $proto=59; break }
            $skip = if ($proto -eq 44) { 8 } else { 8*(1+[int]$Bytes[$offset+1]) }
            $proto = $Bytes[$offset]
            $offset += $skip
        }
        if ($proto -notin 6,17 -or $offset+8 -gt $end) { continue }
        $port = 256*[int]$Bytes[$offset+2]+$Bytes[$offset+3]
        if ($dst -eq $Net.directIP -and $physical -and $proto -eq 6 -and $port -eq 443 -and
            $offset+20 -le $end -and ($Bytes[$offset+13] -band 0x17) -eq 2) {
            $counts.physicalDirect++
        }
        if ($port -ne 53) { continue }
        $dns = $offset+8
        if ($proto -eq 6) {
            if ($offset+20 -gt $end) { continue }
            $header = 4*($Bytes[$offset+12] -shr 4)
            if ($header -lt 20) { continue }
            $dns = $offset+$header+2
        }
        if ($dns+13 -gt $end -or ($Bytes[$dns+2] -band 128) -or
            ($Bytes[$dns+4] -eq 0 -and $Bytes[$dns+5] -eq 0)) { continue }
        $size = [int]$Bytes[$dns+12]
        if (!$size -or $size -gt 63 -or $dns+13+$size -gt $end) { continue }
        $label = [Text.Encoding]::ASCII.GetString($Bytes,$dns+13,$size)
        if (!$names.ContainsKey($label)) { continue }
        if (!$physical) { $counts.unknown++; continue }
        if ($names[$label] -eq 'protected') { $counts["protectedDNS$family"]++ }
        else { $counts["directDNS$family"]++; $counts[$names[$label]]++ }
    }
    return $counts
}

function Get-NetworkCode026($Baseline, $Active, $Facts) {
    # Never allow a missing control to conceal a leak or cleanup failure.
    if ($Active.physicalProtected -gt 0 -or $Active.protectedDNS4 -gt 0 -or
        $Active.protectedDNS6 -gt 0 -or $Facts.directLeak -or $Facts.failed) { return 1 }
    if (!$Baseline.physicalProtected -or !$Baseline.physicalDirect -or !$Baseline.baselineDNS -or
        !($Baseline.protectedDNS4 + $Baseline.protectedDNS6) -or !$Active.physicalDirect -or
        !$Active.beforeDNS -or !$Active.outageDNS -or !$Active.afterDNS -or
        $Active.unknown -or $Facts.captureLimit -or !$Facts.killSwitch -or
        !$Facts.beforeTun -or !$Facts.afterTun -or !$Facts.directBefore -or !$Facts.directDuring -or
        !$Facts.directAfter -or !$Facts.protectedAttempt -or !$Facts.dnsAttempts -or
        !$Facts.recoveryProbes -or !$Facts.recovered -or !$Facts.reconnecting -or !$Facts.newSession) { return 2 }
    return 0
}
