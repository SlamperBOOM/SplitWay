"""Read-only checks in the VM's original namespace. Keep all addresses in memory."""
import ipaddress
import json
import os
import socket
import struct
import subprocess
import sys
import time
from collections import Counter
from contextlib import contextmanager
from pathlib import Path


class Unavailable(Exception):
    """Only a fixed component name may leave this process."""


def command(label, *args):
    for attempt in (1, 2):
        try:
            p = subprocess.run(args, capture_output=True, timeout=5, check=True)
            if p.stderr:
                raise Unavailable(label)
            return p.stdout
        except subprocess.TimeoutExpired:
            # A paused guest can exhaust a command's wall-clock timeout.
            # Never reuse partial output or retry a completed mismatch.
            if attempt == 2:
                raise Unavailable(label) from None
        except (OSError, subprocess.SubprocessError):
            raise Unavailable(label) from None


def routes(family):
    """Preserve duplicate routes, policy tables, flags and every field but the timer."""
    label = "routes-" + family
    data = command(label, "ip", "-j", "-" + family, "route", "show", "table", "all", "exact", "default")
    try:
        rows = json.loads(data)
        if not isinstance(rows, list):
            raise ValueError()
        result = []
        for row in rows:
            if not isinstance(row, dict) or row.get("dst") != "default":
                raise ValueError()
            remaining = row.get("expires")
            if "expires" in row:
                if type(remaining) is not int:
                    raise ValueError()
                # Never equate a permanent route with a leased one.
                row["expires"] = True
            result.append((json.dumps(row, sort_keys=True), remaining))
        return sorted(result)
    except (ValueError, TypeError):
        raise Unavailable(label) from None


def snapshot():
    state = {}
    for family in ("4", "6"):
        name = "rules-" + family
        state[name] = command(name, "ip", "-o", "-" + family, "rule", "show")
    state["routes-4"] = routes("4")
    for name, args in (("firewall", ("nft", "list", "tables")), ("dns", ("resolvectl", "dns")),
                       ("domains", ("resolvectl", "domain"))):
        state[name] = sorted(command(name, *args).splitlines())
    try:
        state["interfaces"] = sorted(socket.if_nameindex())
        state["resolver"] = Path("/etc/resolv.conf").read_bytes()
    except OSError:
        raise Unavailable("interfaces-resolver") from None
    state["routes-6"] = routes("6")
    return state


def identities(rows):
    return Counter(key for key, _ in rows)


def router_advertisement(key):
    # NetworkManager can install an RA default with no kernel lifetime.
    # It may briefly disappear during renewal, but must then come back.
    row = json.loads(key)
    try:
        gateway = ipaddress.IPv6Address(row.get("gateway", ""))
    except ValueError:
        return False
    # networkd on Ubuntu 26.04 may represent a single router as a nexthop
    # object. Require the resolved gateway, device AND the same object ID.
    if "nhid" in row and (type(row["nhid"]) is not int or not 0 < row["nhid"] <= 0xffffffff):
        return False
    return (gateway.is_link_local and row.get("protocol") == "ra" and row.get("dev")
            and row["dev"] not in ("lo", "sw-vpn0", "Splitway-Rules")
            and row.get("table", "main") == "main"
            and row.get("type", "unicast") == "unicast" and not row.get("flags")
            and not any(k in row for k in ("nexthops", "encap", "from")))


def expiring_advertisement(key):
    return json.loads(key).get("expires") is True and router_advertisement(key)


def timer_omitted(before, after):
    """Only allow the timer to disappear, matching every other field per route."""
    old, new = identities(before), identities(after)
    missing, added = old - new, new - old
    expected = Counter()
    for key in missing:
        if old[key] != 1 or not expiring_advertisement(key):
            return False
        row = json.loads(key)
        del row["expires"]
        expected[json.dumps(row, sort_keys=True)] += 1
    return bool(expected) and added == expected and all(new[k] == 1 for k in added)


# Linux uapi/linux/{netlink,rtnetlink}.h. No requests are sent on this socket.
RTM_NEWROUTE, RTM_DELROUTE, RTMGRP_IPV6_ROUTE = 24, 25, 0x400
RT_TABLE_MAIN, RTPROT_RA, RTN_UNICAST = 254, 9, 1
RTA_OIF, RTA_GATEWAY, RTA_PRIORITY, RTA_NH_ID = 4, 5, 6, 30


def route_event(packet):
    """Read an IPv6 default notification. Ambiguous packets cannot excuse loss."""
    length, kind, _, sequence, port = struct.unpack_from("=IHHII", packet)
    if length != len(packet) or kind not in (RTM_NEWROUTE, RTM_DELROUTE):
        raise ValueError()
    family, dst, src, _, table, proto, _, route_type, _ = struct.unpack_from("=8BI", packet, 16)
    if (family, dst, src, table, route_type) != (socket.AF_INET6, 0, 0, RT_TABLE_MAIN, RTN_UNICAST):
        return None
    attrs = {}
    offset = 28
    while offset < length:
        size, key = struct.unpack_from("=HH", packet, offset)
        if size < 4 or offset + size > length or key in attrs:
            raise ValueError()
        attrs[key] = packet[offset+4:offset+size]
        offset += (size+3) & ~3
    if not {RTA_OIF, RTA_GATEWAY, RTA_PRIORITY} <= attrs.keys():
        return None
    index, = struct.unpack("=I", attrs[RTA_OIF])
    metric, = struct.unpack("=I", attrs[RTA_PRIORITY])
    nhid = None
    if RTA_NH_ID in attrs:
        nhid, = struct.unpack("=I", attrs[RTA_NH_ID])
    # A program request carries a port and/or sequence. Port 1 alone is
    # not proof of expiry, even for the socket activated by systemd.
    identity = (index, attrs[RTA_GATEWAY], metric, nhid)
    if kind == RTM_NEWROUTE and proto == RTPROT_RA:
        return identity, "new"
    if kind == RTM_DELROUTE and proto == RTPROT_RA and sequence == port == 0:
        return identity, "kernel-delete"
    if kind == RTM_DELROUTE and proto == RTPROT_RA and nhid and sequence and port == 1:
        return identity, "manager-delete"
    return identity, "other"


@contextmanager
def route_listener():
    # On a restricted VM the additional source of expiry evidence may be
    # unavailable. In that case every missing default is still a failure.
    listener = None
    try:
        try:
            listener = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, socket.NETLINK_ROUTE)
            listener.bind((0, RTMGRP_IPV6_ROUTE))
            listener.setblocking(False)
        except (OSError, AttributeError):
            yield None
        else:
            yield listener
    finally:
        if listener is not None:
            listener.close()


def ndisc_deadlines():
    """Corroborate single-hop RA leases using networkd's absolute boot clock."""
    data = json.loads(command("networkd", "networkctl", "--json=short", "status"))
    offset = time.monotonic() - time.clock_gettime(time.CLOCK_BOOTTIME)

    def advertised(item):
        return (item.get("ConfigSource") == "NDisc" and item.get("ConfigState") == "configured"
                and item.get("Family") == socket.AF_INET6 and item.get("Protocol") == RTPROT_RA
                and item.get("Flags") == 0 and isinstance(item.get("ConfigProvider"), list)
                and len(item["ConfigProvider"]) == 16)

    hops = {}
    for link in data["Interfaces"]:
        for hop in link.get("NextHops", []):
            if (advertised(hop) and hop.get("Blackhole") is False
                    and hop["Gateway"] == hop["ConfigProvider"]):
                if hop["ID"] in hops:
                    raise ValueError()
                hops[hop["ID"]] = link["Index"], bytes(hop["Gateway"])
    deadlines = {}
    for route in data["Routes"]:
        nhid = route.get("NextHopID")
        if (nhid not in hops or not advertised(route) or route["Table"] != RT_TABLE_MAIN
                or route["Type"] != RTN_UNICAST or route["DestinationPrefixLength"] != 0
                or route.get("SourcePrefixLength", 0) != 0 or route["Destination"] != [0]*16):
            continue
        index, gateway = hops[nhid]
        if bytes(route["ConfigProvider"]) == gateway and type(route.get("LifetimeUSec")) is int:
            identity = (index, gateway, route["Priority"], nhid)
            if identity in deadlines:
                raise ValueError()
            deadlines[identity] = offset + route["LifetimeUSec"]/1_000_000
    return deadlines


class Expiry:
    """Only allow a matching removal after a measured advertisement lifetime."""

    def __init__(self, rows, interfaces, measured):
        indices = {name: index for index, name in interfaces}
        self.pending = {}
        self.expired = set()
        self.blocked = set()
        self.deadlines = {}
        self.managed = set()
        self.last_drain = None
        self.incomplete = False
        for key, left in rows:
            if left is None or not expiring_advertisement(key):
                continue
            row = json.loads(key)
            if row["dev"] not in indices or type(row.get("metric")) is not int:
                continue
            identity = (indices[row["dev"]], ipaddress.IPv6Address(row["gateway"]).packed,
                        row["metric"], row.get("nhid"))
            if identity in self.pending:
                self.blocked.add(identity)
            self.pending[identity] = key, measured + left

    def check_deadlines(self):
        # networkd may own the timer instead of the kernel on 26.04. Only
        # query it for a leased nexthop about to expire. A missing service
        # or unsupported schema leaves the strict comparison in force.
        now = time.monotonic()
        due = [i for i, (k, t) in self.pending.items()
               if i[3] and i not in self.blocked and k not in self.expired
               and i not in self.deadlines and 0 < t-now <= 8]
        if not due:
            return
        self.deadlines.update(dict.fromkeys(due))
        try:
            deadlines = ndisc_deadlines()
            current = routes("6")
        except (Unavailable, AttributeError, KeyError, TypeError, ValueError, OverflowError, OSError):
            return
        measured = time.monotonic()
        for identity in due:
            key, original = self.pending[identity]
            absolute = deadlines.get(identity)
            live = [left for route, left in current if route == key]
            if absolute is None or len(live) != 1 or live[0] is None or live[0] <= 0:
                continue
            # iproute2 reports whole seconds. A renewed lease schedules a
            # new observation. Never move an expiry to an earlier second.
            if abs(measured + live[0] - absolute) > 1.25 or absolute < original - .25:
                continue
            self.pending[identity] = key, max(original, absolute)
            if absolute - measured > 9:
                del self.deadlines[identity]
            else:
                self.deadlines[identity] = absolute

    def event(self, packet):
        item = route_event(packet)
        if not item:
            return
        identity, kind = item
        if identity not in self.pending or identity in self.blocked:
            return
        key, deadline = self.pending[identity]
        if kind == "kernel-delete" and time.monotonic() >= deadline:
            self.expired.add(key)
            return
        if kind == "manager-delete":
            absolute = self.deadlines.get(identity)
            now = time.monotonic()
            # Never grant credit to an old request queued across a pause.
            if (absolute is not None and now >= deadline and 0 <= now-absolute <= 2
                    and self.last_drain is not None and 0 <= now-self.last_drain <= 1):
                self.expired.add(key)
                self.managed.add(key)
                return
        if kind == "new" and key not in self.expired:
            # A router may renew the same lease. Never carry the previous
            # deadline across a replacement or infer a renewal from a gap.
            live = [left for route, left in routes("6") if route == key]
            if len(live) == 1 and live[0] > 0 and time.monotonic() + live[0] >= deadline:
                self.pending[identity] = key, time.monotonic() + live[0]
                self.deadlines.pop(identity, None)
                return
        self.expired.discard(key)
        self.managed.discard(key)
        self.blocked.add(identity)

    def drain(self, listener):
        if not self.pending:
            return
        try:
            if listener is None:
                raise Unavailable("events")
            for _ in range(256):
                packet, origin = listener.recvfrom(65536)
                if origin[0] != 0:
                    raise ValueError()
                self.event(packet)
        except BlockingIOError:
            self.last_drain = time.monotonic()
            return
        except (OSError, ValueError, struct.error, Unavailable):
            pass
        # A dropped message, overrun or unsupported format disables the
        # exception. The two complete route comparisons are still required.
        self.pending.clear()
        self.expired.clear()
        self.managed.clear()
        self.incomplete = True

    def watch(self, parent, listener):
        while not Path("vm-finish").exists():
            if os.getppid() != parent or Path("vm-cancel").exists():
                raise Unavailable("parent")
            self.drain(listener)
            self.check_deadlines()
            time.sleep(.25)


def changed_fields(added, removed):
    """Report field names only, never IPs, device names or route hashes."""
    if not added or not removed:
        return []

    def values(items, field):
        return Counter(json.dumps(json.loads(k).get(field), sort_keys=True)
                       for k in items.elements())

    fields = ("gateway", "dev", "metric", "protocol", "pref", "table",
              "flags", "type", "expires", "nhid", "nexthops")
    return [k for k in fields if values(added, k) != values(removed, k)]


def difference(before, after, expired_keys=(), managed_keys=()):
    changed = []
    detail = {}
    for key in before:
        if not key.startswith("routes-"):
            if before[key] != after[key]:
                changed.append(key)
            continue
        old, new = identities(before[key]), identities(after[key])
        added, removed = new - old, old - new
        expired = set()
        if key == "routes-6":
            expired = {k for k in expired_keys if old[k] == 1 and k not in new
                       and expiring_advertisement(k)}
            expired.update(k for k, left in after[key] if left is not None and left < 0
                           and old[k] == new[k] == 1 and expiring_advertisement(k))
            for item in expired:
                removed.pop(item, None)
        if added or removed:
            changed.append(key)
        missing_ra = [k for k in removed if key == "routes-6" and old[k] == 1 and router_advertisement(k)]
        detail[key] = dict(before=sum(old.values()), after=sum(new.values()),
                           added=sum(added.values()), removed=sum(removed.values()),
                           expired=len(expired), collected=len(expired-new.keys()),
                           networkd=len((expired-new.keys()).intersection(managed_keys)),
                           missing_ra=len(missing_ra), untimed_ra=sum(not expiring_advertisement(k) for k in missing_ra),
                           fields=changed_fields(added, removed))
    return changed, detail


def baseline():
    last = None
    for attempt in range(1, 7):
        sample = snapshot()
        measured = time.monotonic()
        if last is not None and not difference(last, sample)[0]:
            return sample, attempt, measured
        last = sample
        time.sleep(1)
    raise Unavailable("unstable-baseline")


def verify(before, expiry, listener):
    observed = set()
    previous = None
    for attempt in range(1, 11):
        current = snapshot()
        expiry.drain(listener)
        changed, detail = difference(before, current, expiry.expired, expiry.managed)
        observed.update(changed)
        result = dict(attempts=attempt, changed=changed, observed=sorted(observed), routes=detail,
                      events_incomplete=expiry.incomplete)
        if not changed and previous == detail:
            return dict(result, status="verified")
        # Only a missing advertisement may settle. A new gateway, changed
        # metric or missing permanent route is a failure on the first read.
        ipv6 = detail["routes-6"]
        # iproute2 can omit the expires attribute for a tick at exactly
        # zero. Its disappearance must still resolve to two valid samples.
        timer_gap = ipv6["fields"] == ["expires"] and timer_omitted(before["routes-6"], current["routes-6"])
        if changed and (changed != ["routes-6"] or (ipv6["added"] and not timer_gap)
                        or ipv6["removed"] != ipv6["missing_ra"]):
            break
        previous = None if changed else detail
        if attempt < 10:
            time.sleep(1)
    return dict(result, status="changed" if changed else "unstable")


def main():
    try:
        parent = os.getppid()
        # Subscribe before the first sample, so an early removal cannot
        # escape observation while the baseline is being established.
        with route_listener() as listener:
            before, count, measured = baseline()
            expiry = Expiry(before["routes-6"], before["interfaces"], measured)
            Path("vm-ready").touch(exist_ok=False)
            expiry.watch(parent, listener)
            result = verify(before, expiry, listener)
        result["baseline_attempts"] = count
    except Unavailable as e:
        result = dict(status="unavailable", component=str(e))
    except Exception:
        result = dict(status="unavailable", component="observer")
    print("VM_NETWORK", json.dumps(result, separators=(",", ":")))
    return 0 if result["status"] == "verified" else 1


if __name__ == "__main__":
    sys.exit(main())
