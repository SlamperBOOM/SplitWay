# IPC errors may contain addresses, URLs and sidecar output. Return literals only.
function Get-ConnectDiagnostic($ErrorInfo) {
    if ($null -eq $ErrorInfo) { return 'NONE' }
    if ($ErrorInfo.code -isnot [string]) { return 'UNKNOWN' }
    $detail = if ($ErrorInfo.message -is [string]) { $ErrorInfo.message } else { '' }
    switch -CaseSensitive ($ErrorInfo.code) {
        'AUTH_FAILED'         { return 'AUTH_FAILED' }
        'DRIVER_MISSING'      { return 'DRIVER_MISSING' }
        'POLICY_APPLY_FAILED' { return 'POLICY_APPLY_FAILED' }
        'SERVER_UNREACHABLE' {
            if ($detail.StartsWith('cannot resolve the proxy server ')) { return 'SERVER_UNREACHABLE PROXY_RESOLUTION' }
            return 'SERVER_UNREACHABLE'
        }
        'ENGINE_START_FAILED' {
            if ($detail.StartsWith('singbox: exited during start:')) { return 'ENGINE_START_FAILED EARLY_EXIT' }
            if ($detail.StartsWith('singbox: TUN not up before deadline:')) { return 'ENGINE_START_FAILED TUN_TIMEOUT' }
            return 'ENGINE_START_FAILED'
        }
        'VERIFY_FAILED' {
            # CheckProxy can return an io.ReadFull error without a TCP prefix.
            if ($detail -ceq 'EOF') { return 'VERIFY_FAILED EOF' }
            if ($detail -ceq 'unexpected EOF') { return 'VERIFY_FAILED UNEXPECTED_EOF' }
            if ($detail -eq 'context deadline exceeded') { return 'VERIFY_FAILED DEADLINE' }
            if ($detail -eq 'context canceled') { return 'VERIFY_FAILED CANCELED' }
            if ($detail -eq 'connection ended during verification') { return 'VERIFY_FAILED CONNECTION_ENDED' }
            if ($detail -in 'probe: exit has no DNS server','missing proxy DNS') { return 'VERIFY_FAILED MISSING_DNS' }
            if ($detail.StartsWith('route ip+net:')) { return 'VERIFY_FAILED INTERFACE_LOOKUP' }
            if ($detail.StartsWith('probe: route to the VPN resolver ')) { return 'VERIFY_FAILED RESOLVER_ROUTE' }
            if ($detail.StartsWith('probe: route to the VPN server ')) { return 'VERIFY_FAILED SERVER_ROUTE' }
            if ($detail -eq 'probe: protected destination outside the TUN') { return 'VERIFY_FAILED PROTECTED_ROUTE' }
            if ($detail -eq 'invalid proxy DNS response') { return 'VERIFY_FAILED PROXY_DNS_RESPONSE' }
            if ($detail -eq 'data plane exited during verification') { return 'VERIFY_FAILED ENGINE_EXIT' }
            if ($detail -match '^(dial|read|write) tcp[46]? ') {
                if ($detail -match '(i/o timeout|context deadline exceeded)$') { return 'VERIFY_FAILED TCP_TIMEOUT' }
                if ($detail -match '(connection reset by peer|forcibly closed by the remote host)\.?$') { return 'VERIFY_FAILED TCP_RESET' }
                if ($detail.EndsWith('use of closed network connection')) { return 'VERIFY_FAILED TCP_CLOSED' }
                return 'VERIFY_FAILED TCP_ERROR'
            }
            if (!$detail) { return 'VERIFY_FAILED NO_DETAIL' }
            return 'VERIFY_FAILED OTHER'
        }
        default { return 'UNKNOWN' }
    }
}
