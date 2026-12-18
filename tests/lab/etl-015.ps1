# Windows PowerShell 5.1. Read the stopped guest PktMon trace before cleanup.
# Only SYN counts leave this file. No capture is started and no payload is logged.

function Get-EtlProbeTarget([byte[]]$Bytes,[string[]]$Tun,[string]$TunnelIP,[string]$BypassIP,[hashtable]$ProbePorts) {
    # The guest capture uses --pkt-size 128. Accept raw IPv4 or an Ethernet
    # frame with at most one VLAN tag. Require the complete header-only SYN.
    if ($Bytes.Length -lt 40 -or $Bytes.Length -gt 128) { return }
    $ip = 0
    $type = 256 * [int]$Bytes[12] + $Bytes[13]
    if ($type -in 0x8100,0x88A8) {
        $type = 256 * [int]$Bytes[16] + $Bytes[17]
        if ($type -ne 0x0800) { return }
        $ip = 18
    } elseif ($type -eq 0x0800) { $ip = 14 }
    if ($Bytes.Length -lt $ip+40 -or ($Bytes[$ip] -shr 4) -ne 4 -or $Bytes[$ip+9] -ne 6) { return }
    if (($Bytes[$ip+6] -band 0xbf) -or $Bytes[$ip+7]) { return }
    $total = 256 * [int]$Bytes[$ip+2] + $Bytes[$ip+3]
    $ihl = 4 * ($Bytes[$ip] -band 15)
    if ($ihl -lt 20 -or $total -lt $ihl+20 -or $ip+$total -gt $Bytes.Length) { return }
    if (!$ip -and $total -ne $Bytes.Length) { return }
    $tcp = $ip + $ihl
    $hlen = 4 * ($Bytes[$tcp+12] -shr 4)
    if ($hlen -lt 20 -or $ihl+$hlen -ne $total -or ($Bytes[$tcp+13] -band 0x3f) -ne 2) { return }
    if ($Bytes[$tcp+2] -ne 1 -or $Bytes[$tcp+3] -ne 187) { return }
    $src = $Bytes[($ip+12)..($ip+15)] -join '.'
    $dst = $Bytes[($ip+16)..($ip+19)] -join '.'
    if ($src -notin $Tun -or $dst -notin @($TunnelIP,$BypassIP) -or $TunnelIP -eq $BypassIP) { return }
    $port = 256 * [int]$Bytes[$tcp] + $Bytes[$tcp+1]
    if (!$port -or $port -notin $ProbePorts[$dst]) { return }
    if ($dst -eq $TunnelIP) { return 'tunTunnel' }
    return 'tunBypass'
}

function Read-EtlProbeEvents($Reader,[string[]]$Tun,[string]$TunnelIP,[string]$BypassIP,
    [hashtable]$ProbePorts,[int]$MaxRecords=20000,[int]$TimeoutMs=6000) {
    $result = @{status='unavailable';tunTunnel=0;tunBypass=0;records=0;frames=0;ambiguous=0}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $remaining = $TimeoutMs - $timer.ElapsedMilliseconds
        if ($remaining -le 0 -or $result.records -ge $MaxRecords) { $result.status='limited'; break }
        $record = $Reader.ReadEvent([TimeSpan]::FromMilliseconds($remaining))
        if ($null -eq $record) {
            if ($timer.ElapsedMilliseconds -ge $TimeoutMs) { $result.status='limited' }
            elseif ($result.frames -and !$result.ambiguous) { $result.status='measured' }
            break
        }
        try {
            $result.records++
            if ($record.ProviderName -ine 'Microsoft-Windows-PktMon') { continue }
            $frame = $null
            foreach ($field in $record.Properties) {
                if ($field.Value -isnot [byte[]]) { continue }
                if ($null -ne $frame) { $result.ambiguous++; $frame = $null; break }
                $frame = $field.Value
            }
            if ($null -eq $frame) { continue }
            $result.frames++
            $target = Get-EtlProbeTarget $frame $Tun $TunnelIP $BypassIP $ProbePorts
            if ($target) { $result[$target]++ }
        } finally { $record.Dispose() }
    }
    return $result
}

function Get-EtlTunEvidence([string]$Path,[string[]]$Tun,[string]$TunnelIP,[string]$BypassIP,[hashtable]$ProbePorts) {
    $ErrorActionPreference = 'Stop'
    $missing = @{status='unavailable';tunTunnel=0;tunBypass=0;records=0;frames=0;ambiguous=0}
    try {
        if ($Path -notmatch '^[A-Za-z]:\\.+\.etl$' -or !$Tun.Count -or !$ProbePorts) { return $missing }
        $file = [IO.FileInfo]::new($Path)
        if (!$file.Exists -or !$file.Length) { return $missing }
        if ($file.Length -gt 48MB) { $missing.status='limited'; return $missing }
        $reader = [System.Diagnostics.Eventing.Reader.EventLogReader]::new(
            $file.FullName,[System.Diagnostics.Eventing.Reader.PathType]::FilePath)
        try { $observed = Read-EtlProbeEvents $reader $Tun $TunnelIP $BypassIP $ProbePorts }
        finally { $reader.Dispose() }
        return $observed
    } catch { return $missing }
}

function Get-VerifiedRouteVerdict($Baseline,$Active,$SocketEvidence,$Etl) {
    $primary = Get-RouteVerdict $Baseline $Active $SocketEvidence
    if ($primary -ne 2) { return $primary }
    # Never infer a packet from the socket alone or mix two partial TUN captures.
    if ($Etl.status -cne 'measured' -or $Etl.tunTunnel -lt 1 -or $Etl.tunBypass -lt 1 -or
        $null -eq $Active.physicalTunnel -or !$SocketEvidence.tunnelOnTun -or !$SocketEvidence.bypassOnTun) {
        return 2
    }
    $combined = @{physicalTunnel=$Active.physicalTunnel;physicalBypass=$Active.physicalBypass
                  tunTunnel=$Etl.tunTunnel;tunBypass=$Etl.tunBypass}
    return Get-RouteVerdict $Baseline $combined $SocketEvidence
}
