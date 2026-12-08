# Quickstart: Simple Policies and an Always-Reachable Local Network

Lab scenarios for feature 004. Q1-Q3 run in VM `CVPN-Lab` with `tests/lab/run-004.ps1` (bundle `CustomVPNClient-lab\run\004\`, host VPN off). Q4 runs on the developer's own machine. Results go under "Results" at the end.

Configs and links are read from the lab folder only; nothing from there is copied into the repository.

## Q1 No policy, kill switch on, LAN reachable (SC-001, US2 scenario 1-2)

1. Import an AmneziaWG profile; it has no policy (US1 scenario 4). Turn the kill switch on.
2. Connect.
3. Expect: the public address is the VPN exit's; the LAN gateway (and any LAN host given in `<lab>\lan-host.txt`) answers ping and TCP; the exit's DNS server answers a query through the tunnel (its route goes through the tunnel adapter, not the physical one).

## Q2 Whitelist naming a private range (US2 scenario 3)

1. Create a policy "Q2" of type whitelist with one rule: the exit's tunnel subnet or a private range served behind the VPN (`<lab>\vpn-private-range.txt`; without it the script uses the AWG `[Interface] Address` prefix).
2. Give it to the profile and connect.
3. Expect: traffic to the named range takes the tunnel (route lookup through the TUN); the LAN gateway still answers directly.

## Q3 Leak test (SC-002)

For each of: no policy, a blacklist with one public address, a whitelist with one public address:

1. Connect with the kill switch on and capture the physical adapter with `pktmon` for 20 s while browsing three sites and resolving three names.
2. Expect: every packet on the physical adapter goes to the VPN server, a local range, or (blacklist only) the listed address. Nothing else.

## Q4 Upgrade keeps the rules (SC-003)

1. On the developer's machine, note every policy, its mode and rule count (`policy.list`, `rules.list.get`) with the installed client.
2. Install the new build over it.
3. Expect: blacklist and whitelist policies keep their name, type and rules; profiles on a mode-off policy now have no policy; the service log shows `converted policies to version 2` once, and not on the next start.

## Results

Not run yet.
