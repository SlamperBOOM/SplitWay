"""Unprivileged regression tests. Run with python3 packaging/linux/lab/test_qa.py."""

from pathlib import Path
import json
import subprocess
import tempfile
import shutil
import socket
import struct
import sys
import unittest
from unittest import mock

import clock_guard
import network_state
import report


def snapshot(**changes):
    state=dict(guard=True, rules_restored=True, dns_restored=True, domains_restored=True,
               tun=False, native=False, busy_tables=[], daemon=None, relay=None, fixtures=None,
               dns_packets=[0,0], verification_stages=["policy-read-timeout"])
    state.update(changes)
    return json.dumps(state)


def paused_connect(**changes):
    return ("RUN VLESS TLS gRPC\nDIAG protocols scheduling gap seconds 10.5\n"
            "DIAG protocols connect blacklist ConnectError 10.5s "+snapshot(**changes)+"\n"
            "ConnectError: connect blacklist VERIFY_FAILED\n"
            "GROUP protocols PARTIAL 27\nMETRICS protocols max_pause_ms=10400\n"
            "OUTER protocols max_pause_ms=10394 steal_ms=0 drift_ms=0\n")


TRAY_EVIDENCE=("START desktop\nPASS GUI primary split path before tray switch\n"
               "PASS GUI tray action available Backup\nDIAG tray switch backup tun=1 path=vpn\n"
               "PASS GUI tray switched to backup\nPASS GUI tray disconnect removed the tunnel\n"
               "END desktop 0\n")


class LauncherTests(unittest.TestCase):
    def test_root_only_launch_recommends_the_current_bundle(self):
        body=Path(__file__).with_name("bundle.sh").read_text()
        guard=next(line for line in body.splitlines() if line.startswith("[[ ${SUDO_UID:-}"))
        for filename in ("SplitWay-Ubuntu.sh","SplitWay-Ubuntu-QA8.sh"):
            command="set -eu\nfail() { echo \"$*\" >&2; exit 1; }\n"+guard.replace("@SCRIPT@",filename)
            for env in ({},{"SUDO_UID":"0","SUDO_USER":"root"},{"SUDO_UID":"1000"},{"SUDO_UID":"1000","SUDO_USER":"root"}):
                with self.subTest(script=filename,env=env):
                    result=subprocess.run(["bash","-c",command],env=env,text=True,capture_output=True,timeout=5)
                    self.assertEqual(result.returncode,1)
                    self.assertEqual(len(result.stderr.splitlines()),1)
                    self.assertTrue(result.stderr.rstrip().endswith("sudo bash ./"+filename),result.stderr)

    def test_package_manager_waits_only_for_a_busy_lock(self):
        body=Path(__file__).with_name("accept.sh").read_text()
        step="package_step() {"+body.split("package_step() {",1)[1].split("\n}",1)[0]+"\n}\n"
        shell=step+r"""
set -euo pipefail
# Bash normally increments SECONDS while the mocked commands run. Unset
# it first so only the simulated sleep advances this test's clock.
unset SECONDS
SECONDS=0
n=0
check_idle() { echo idle; }
die() { echo "$*"; exit 1; }
sleep() { SECONDS=$((SECONDS+$1)); }
install_package() {
    n=$((n+1))
    echo attempt >> calls
    if (( n>1 )) && [[ $4 != busy ]]; then return 0; fi
    printf '%s\n' "$2"
    return "$3"
}
package_step "$1" install_package "$@" || exit $?
"""
        front="dpkg: error: dpkg frontend lock was locked by another process with pid 909"
        db="dpkg: error: dpkg database lock was locked by another process with pid 88"
        named="dpkg: error: dpkg frontend lock was locked by /usr/bin/python3.14 process with pid 1189"
        lists="E: Could not get lock /var/lib/apt/lists/lock. It is held by process 52 (apt)"
        for kind,message,rc,mode,count,result in (
                ("dpkg",front,2,"free",2,0),("dpkg",db,2,"free",2,0),
                ("dpkg",named,2,"free",2,0),("dpkg",named+" failed",2,"free",1,2),
                ("lists",lists+"\nE: Unable to lock directory /var/lib/apt/lists/",100,"free",2,0),
                ("lists",lists+"\nE: Repository unavailable",100,"free",1,100),
                ("dpkg",front,1,"free",1,1),("dpkg","unpacking splitway\n"+front,2,"free",1,2),
                ("dpkg","dpkg: error: corrupted package",2,"free",1,2),
                ("dpkg",front,2,"busy",81,1)):
            with self.subTest(message=message,mode=mode),tempfile.TemporaryDirectory() as tmp:
                proc=subprocess.run(["bash","-c",shell,"test",kind,message,str(rc),mode],
                                    cwd=tmp,text=True,capture_output=True,timeout=10)
                self.assertEqual(proc.returncode,result,proc.stderr)
                self.assertEqual(Path(tmp,"calls").read_text().count("attempt"),count)
                self.assertEqual(proc.stdout.count("idle"),count if kind=="dpkg" else 0)
                log=Path(tmp,"checks.log")
                if result==0:
                    self.assertIn("LOCK released "+kind,log.read_text())
                elif log.exists():
                    self.assertNotIn("LOCK released",log.read_text())

    def test_vm_uses_latest_supported_bundle_in_shared_directory(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "SplitWay lab"
            root.mkdir()
            wrapper = root / "test.sh"
            shutil.copyfile(Path(__file__).resolve().parents[1] / "test.sh", wrapper)
            for suffix in ("", "-QA3", "-QA4", "-QA5", "-QA6", "-QA7", "-QA8"):
                name = f"SplitWay-Ubuntu{suffix}.sh"
                (root / name).write_text('echo "${0##*/}"\n')
                with self.subTest(bundle=name):
                    result = subprocess.run(["bash", str(wrapper), "--vm"], text=True,
                                            capture_output=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.strip(), name)


class VMNetworkTests(unittest.TestCase):
    def setUp(self):
        self.ad = dict(dst="default", gateway="fe80::a90", dev="testnet",
                       protocol="ra", metric=300, flags=[], pref="medium", expires=60)
        self.now = 0
        clock = mock.patch.object(network_state.time, "monotonic", lambda: self.now)
        clock.start()
        self.addCleanup(clock.stop)

    def state(self, *rows):
        with mock.patch.object(network_state, "command", return_value=json.dumps(rows).encode()):
            return {"routes-4": [], "routes-6": network_state.routes("6"), "dns": [], "rules-6": []}

    def watcher(self, start):
        return network_state.Expiry(start["routes-6"], [(4, "testnet")], self.now)

    def packet(self, kind=25, sequence=0, port=0, gateway="fe80::a90", metric=300,
               index=4, table=254, proto=9, nhid=None):
        def attr(key, value):
            return struct.pack("=HH", 4+len(value), key) + value
        data = (struct.pack("=8BI", socket.AF_INET6, 0, 0, 0, table, proto, 0, 1, 0)
                + attr(4, struct.pack("=I", index)) + attr(6, struct.pack("=I", metric))
                + attr(5, socket.inet_pton(socket.AF_INET6, gateway)))
        if nhid is not None:
            data += attr(30, struct.pack("=I", nhid))
        return struct.pack("=IHHII", 16+len(data), kind, 0, sequence, port) + data

    def verify(self, start, *samples, expiry=None):
        listener = mock.Mock()
        listener.recvfrom.side_effect = BlockingIOError()
        with mock.patch.object(network_state.time, "sleep"), mock.patch.object(
                network_state, "snapshot", side_effect=[*samples]+[samples[-1]]*10):
            result = network_state.verify(start, expiry or self.watcher(start), listener)
            return dict(result, baseline_attempts=2)

    def test_signed_lifetime_and_order_are_not_route_changes(self):
        other = dict(self.ad, gateway="fe80::5", metric=301)
        start = self.state(self.ad, other)
        for seconds in (3599, 0, -2, -60):
            with self.subTest(seconds=seconds):
                end = self.state(other, dict(self.ad, expires=seconds))
                self.assertEqual(self.verify(start, end)["status"], "verified")

    def test_disappearance_requires_positive_evidence_of_expiry(self):
        start = self.state(self.ad)
        watcher = self.watcher(start)
        self.now = 2364
        missing = self.verify(start, self.state(), expiry=watcher)
        self.assertEqual(missing["status"], "changed")
        self.assertEqual(missing["routes"]["routes-6"]["removed"], 1)
        self.now = 0
        watcher = self.watcher(start)
        self.now = 63
        watcher.event(self.packet())
        ok = self.verify(start, self.state(), expiry=watcher)
        self.assertEqual(ok["status"], "verified")
        self.assertEqual(ok["routes"]["routes-6"]["collected"], 1)
        watcher.event(self.packet(kind=24))
        self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")

    def test_only_the_matching_kernel_notification_after_the_deadline_counts(self):
        for when, change in ((8, {}), (90, dict(port=501)), (90, dict(sequence=10)),
                             (90, dict(index=2)), (90, dict(gateway="fe80::1")), (90, dict(metric=301)),
                             (90, dict(table=253)), (90, dict(proto=4)), (90, dict(kind=24))):
            self.now = 0
            start = self.state(self.ad)
            watcher = self.watcher(start)
            self.now = when
            with mock.patch.object(network_state, "routes", return_value=[]):
                watcher.event(self.packet(**change))
            self.now = 2400
            self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")

    def test_ra_nexthop_requires_an_exact_match_even_with_the_same_gateway(self):
        baseline = self.state(dict(self.ad, nhid=200))
        end = self.state()
        for values, expected in (({"nhid": 200}, "verified"), ({}, "changed"), ({"nhid": 201}, "changed"),
                                 ({"nhid": 200, "port": 501}, "changed"),
                                 ({"nhid": 200, "index": 5}, "changed")):
            self.now = 0
            watcher = self.watcher(baseline)
            self.now = 63
            watcher.event(self.packet(**values))
            self.assertEqual(self.verify(baseline, end, expiry=watcher)["status"], expected)
        changed = self.verify(baseline, self.state(dict(self.ad, nhid=201)))
        self.assertEqual(changed["status"], "changed")
        self.assertEqual(changed["routes"]["routes-6"]["fields"], ["nhid"])
        self.assertEqual(self.verify(baseline, end, baseline)["status"], "verified")

    def test_managed_expiry_requires_both_deadlines_and_an_on_time_delete(self):
        baseline = self.state(dict(self.ad, nhid=200))
        current = self.state(dict(self.ad, nhid=200, expires=6))
        packet = self.packet(nhid=200, port=1, sequence=501)
        for lease, checked, observed, deletion, expected in (
                (60.4, 60.2, 60.5, packet, "verified"),
                (60.4, 59.9, 60.1, packet, "changed"),
                (60.4, 30, 60.5, packet, "changed"),
                (60.4, 66, 66.2, packet, "changed"),
                (60.4, 60.2, 60.5, self.packet(nhid=200, port=33, sequence=501), "changed"),
                (60.4, 60.2, 60.5, self.packet(nhid=200, port=1), "changed"),
                (60.4, 60.2, 60.5, self.packet(nhid=201, port=1, sequence=501), "changed"),
                (None, 60.2, 60.5, packet, "changed"),
                (88, 60.2, 60.5, packet, "changed"),
                (145, 145, 145.1, packet, "changed")):
            with self.subTest(lease=lease, checked=checked, observed=observed, expected=expected):
                self.now = 0
                watcher = self.watcher(baseline)
                self.now = 54
                identity = next(iter(watcher.pending))
                with mock.patch.object(network_state, "ndisc_deadlines", return_value={identity:lease}), \
                        mock.patch.object(network_state, "routes", return_value=current["routes-6"]):
                    watcher.check_deadlines()
                self.now = checked
                listener = mock.Mock()
                listener.recvfrom.side_effect = BlockingIOError()
                watcher.drain(listener)
                self.now = observed
                watcher.event(deletion)
                result = self.verify(baseline, self.state(), expiry=watcher)
                self.assertEqual(result["status"], expected)
                self.assertEqual(result["routes"]["routes-6"]["networkd"], int(expected=="verified"))
                parsed = report.vm_network("END faults 0\nVM_NETWORK "+json.dumps(result))
                self.assertEqual(parsed, result)
                if expected == "verified":
                    self.assertIn("systemd-networkd — 1", report.describe_network(result))

    def test_ndisc_lease_requires_matching_link_and_route_from_the_router(self):
        gateway = socket.inet_pton(socket.AF_INET6, self.ad["gateway"])
        advert = dict(Protocol=9, Family=socket.AF_INET6, Flags=0, ConfigState="configured",
                      ConfigProvider=list(gateway), ConfigSource="NDisc")
        nhid = 3160123456
        hop = dict(advert, ID=nhid, Gateway=list(gateway), Blackhole=False)
        route = dict(advert, NextHopID=nhid, Table=254, DestinationPrefixLength=0,
                     Destination=[0]*16, Priority=300, Type=1, LifetimeUSec=107_500_000)
        def leases(h, r):
            payload = dict(Interfaces=[dict(Index=4, NextHops=[h])], Routes=[r])
            with mock.patch.object(network_state, "command", return_value=json.dumps(payload).encode()), \
                    mock.patch.object(network_state.time, "clock_gettime", return_value=47.0), \
                    mock.patch.object(network_state.time, "CLOCK_BOOTTIME", 7, create=True):
                return network_state.ndisc_deadlines()
        self.assertEqual(leases(hop, route), {(4, gateway, 300, nhid):60.5})
        for change in (dict(ID=75), dict(ConfigSource="static"), dict(Gateway=[0]*16),
                       dict(Blackhole=True), dict(ConfigState="removing")):
            self.assertFalse(leases(dict(hop, **change), route))
        for change in (dict(NextHopID=75), dict(Table=123), dict(ConfigProvider=[0]*16),
                       dict(DestinationPrefixLength=16), dict(Protocol=4), dict(LifetimeUSec=True)):
            self.assertFalse(leases(hop, dict(route, **change)))

    def test_no_manager_query_for_ordinary_defaults_or_distant_deadlines(self):
        ordinary = self.watcher(self.state(self.ad))
        managed = self.watcher(self.state(dict(self.ad, nhid=317)))
        with mock.patch.object(network_state, "ndisc_deadlines", side_effect=network_state.Unavailable("networkd")) as fetch:
            managed.check_deadlines()
            self.now = 54
            ordinary.check_deadlines()
            fetch.assert_not_called()
            managed.check_deadlines()
            managed.check_deadlines()
            fetch.assert_called_once()
            self.assertEqual(self.verify(self.state(dict(self.ad, nhid=317)), self.state(), expiry=managed)["status"], "changed")

    def test_renewal_early_or_requested_removal_invalidates_the_old_timer(self):
        for packet in (self.packet(kind=24), self.packet(port=501), self.packet()):
            self.now = 0
            start = self.state(self.ad)
            watcher = self.watcher(start)
            self.now = 5
            with mock.patch.object(network_state, "routes", return_value=[]):
                watcher.event(packet)
            self.now = 100
            watcher.event(self.packet())
            self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")

    def test_a_renewed_route_needs_its_own_deadline(self):
        for elapsed, expected in ((61, "changed"), (125, "verified")):
            self.now = 0
            start = self.state(self.ad)
            watcher = self.watcher(start)
            self.now = 30
            renewed = self.state(dict(self.ad, expires=90))
            with mock.patch.object(network_state, "routes", return_value=renewed["routes-6"]):
                watcher.event(self.packet(kind=24))
            self.now = elapsed
            watcher.event(self.packet())
            self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], expected)

    def test_no_exception_after_lost_truncated_or_ambiguous_messages(self):
        for error in (OSError("lost"), (self.packet()[:-1], (0, 0)), (b"", (0, 0)),
                      (self.packet(), (90, 0)), (self.packet()+self.packet(), (0, 0))):
            self.now = 0
            start = self.state(self.ad)
            watcher = self.watcher(start)
            self.now = 100
            listener = mock.Mock()
            listener.recvfrom.side_effect = [(self.packet(), (0, 0)), error, BlockingIOError()]
            watcher.drain(listener)
            self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")

    def test_notifications_denied_requires_strict_comparison(self):
        start = self.state(self.ad)
        with mock.patch.object(network_state.socket, "socket", side_effect=PermissionError()):
            with network_state.route_listener() as listener:
                self.assertIsNone(listener)
                watcher = self.watcher(start)
                watcher.drain(listener)
                self.assertTrue(watcher.incomplete)
                self.assertEqual(self.verify(start, start, expiry=watcher)["status"], "verified")
                self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")

    def test_baseline_requires_two_matching_samples(self):
        first, second = self.state(), self.state(self.ad)
        with mock.patch.object(network_state.time, "sleep"), mock.patch.object(
                network_state, "snapshot", side_effect=[first, second, first, first]):
            sample, count, _ = network_state.baseline()
            self.assertEqual(sample, first)
            self.assertEqual(count, 4)
        with mock.patch.object(network_state.time, "sleep"), mock.patch.object(
                network_state, "snapshot", side_effect=[first, second]*3):
            with self.assertRaisesRegex(network_state.Unavailable, "unstable-baseline"):
                network_state.baseline()

    def test_timeout_discards_the_incomplete_read(self):
        timeout = subprocess.TimeoutExpired("ip", 5, output=b'[{"dst":"default"}]')
        complete = subprocess.CompletedProcess("ip", 0, stdout=b"[]", stderr=b"")
        with mock.patch.object(network_state.subprocess, "run", side_effect=[timeout, complete]) as run:
            self.assertEqual(network_state.routes("6"), [])
            self.assertEqual(run.call_count, 2)

    def test_only_a_simple_ipv6_router_advertisement_can_expire(self):
        for change in (dict(protocol="static"), dict(table="4200"), dict(protocol="dhcp"),
                       dict(gateway="2001:db8::1"), dict(dev="sw-vpn0"), dict(flags=["linkdown"]),
                       dict(nhid=200), dict(nhid="1"), dict(nhid=0), dict(nhid=True),
                       dict(nexthops=[{}]), dict(type="blackhole")):
            with self.subTest(**change):
                start = self.state(dict(self.ad, expires=-5, **change))
                watcher = self.watcher(start)
                watcher.event(self.packet())
                self.assertEqual(self.verify(start, self.state(), expiry=watcher)["status"], "changed")
        duplicate = dict(self.ad, expires=-2)
        self.assertEqual(self.verify(self.state(duplicate, duplicate), self.state(duplicate))["status"], "changed")

    def test_replacements_and_new_defaults_are_detected_without_reporting_addresses(self):
        start = self.state(self.ad)
        for field, value in (("gateway", "fe80::1"), ("dev", "testnet1"), ("protocol", "static"),
                             ("pref", "high"), ("table", "555"), ("metric", 2), ("flags", ["dead"])):
            with self.subTest(field=field):
                other = dict(self.ad, **{field:value})
                result = self.verify(start, self.state(other))
                self.assertEqual(result["changed"], ["routes-6"])
                self.assertEqual(result["attempts"], 1)
                self.assertIn(field, result["routes"]["routes-6"]["fields"])
                self.assertEqual(self.verify(start, self.state(self.ad, other))["status"], "changed")
                public = json.dumps(result) + report.describe_network(result)
                for secret in ("fe80::", "testnet", "555"):
                    self.assertNotIn(secret, public)

    def test_recovery_needs_two_consecutive_matches(self):
        start = self.state(self.ad)
        empty = self.state()
        recovered = self.verify(start, empty, start, empty, start, start)
        self.assertEqual(recovered["status"], "verified")
        self.assertEqual(recovered["attempts"], 5)
        self.assertEqual(recovered["observed"], ["routes-6"])
        self.assertEqual(self.verify(start, *([empty, start]*5))["status"], "unstable")
        for key in ("routes-4", "dns", "rules-6"):
            changed = dict(start)
            changed[key] = [("extra", None)]
            self.assertEqual(self.verify(start, changed, start)["status"], "changed")
        for protocol in ("dhcp", "static"):
            before = self.state(dict(self.ad, protocol=protocol))
            self.assertEqual(self.verify(before, empty, before)["status"], "changed")
        lease = dict(self.ad)
        del lease["expires"]
        self.assertEqual(self.verify(start, self.state(lease), start)["status"], "verified")
        self.assertEqual(self.verify(start, self.state(lease))["status"], "changed")

    def test_network_manager_advertisement_can_return_without_a_kernel_timer(self):
        advertised = dict(self.ad)
        del advertised["expires"]
        start = self.state(advertised)
        empty = self.state()
        recovered = self.verify(start, empty, empty, start, empty, start, start)
        self.assertEqual(recovered["status"], "verified")
        self.assertEqual(recovered["attempts"], 6)
        self.assertEqual(recovered["observed"], ["routes-6"])
        self.assertEqual(recovered["routes"]["routes-6"]["expired"], 0)
        self.assertEqual(self.verify(start, *([empty, start]*5))["status"], "unstable")

    def test_untimed_advertisement_cannot_be_written_off_as_expired(self):
        advertised = dict(self.ad)
        del advertised["expires"]
        start = self.state(advertised)
        watcher = self.watcher(start)
        self.now = 3600
        watcher.event(self.packet())
        missing = self.verify(start, self.state(), expiry=watcher)
        self.assertEqual(missing["status"], "changed")
        self.assertEqual(missing["attempts"], 10)
        row = missing["routes"]["routes-6"]
        self.assertEqual((row["removed"], row["missing_ra"], row["untimed_ra"]), (1, 1, 1))
        self.assertEqual((row["expired"], row["collected"]), (0, 0))
        self.assertIn("без срока действия", report.describe_network(missing))
        for change in (dict(gateway="fe80::4"), dict(metric=900), dict(protocol="static"),
                       dict(table="456"), dict(expires=100)):
            with self.subTest(**change):
                result = self.verify(start, self.state(dict(advertised, **change)), start)
                self.assertEqual(result["status"], "changed")
                self.assertEqual(result["attempts"], 1)

    def test_timer_omission_cannot_hide_crossed_gateways_or_changed_attributes(self):
        other = dict(self.ad, gateway="fe80::5", metric=301)
        start = self.state(self.ad, other)
        plain, second = dict(self.ad), dict(other)
        del plain["expires"], second["expires"]
        ok = self.verify(start, self.state(plain, second), start)
        self.assertEqual(ok["status"], "verified")
        crossed = self.state(dict(plain, metric=301), dict(second, metric=300))
        modified = self.state(dict(plain, mtu=1300), second)
        for state in (crossed, modified):
            rejected = self.verify(start, state, start)
            self.assertEqual(rejected["status"], "changed")
            self.assertEqual(rejected["attempts"], 1)

    def test_unreadable_data_is_not_an_empty_routing_table(self):
        for raw in (b"", b"{}", b"[{}]", b'[{"dst":"default","expires":"-2"}]', b"broken"):
            with mock.patch.object(network_state, "command", return_value=raw):
                with self.assertRaisesRegex(network_state.Unavailable, "^routes-6$"):
                    network_state.routes("6")
        for issue in (FileNotFoundError(), subprocess.TimeoutExpired("ip", 1),
                      subprocess.CalledProcessError(1, ["ip"], output=b"fe80::a90")):
            with mock.patch.object(network_state.subprocess, "run", side_effect=issue):
                with self.assertRaisesRegex(network_state.Unavailable, "^routes-6$"):
                    network_state.routes("6")

    def test_network_receipt_is_required_and_consistent(self):
        start = self.state(self.ad)
        result = self.verify(start, start)
        header = "END faults 0\n"
        receipt = "VM_NETWORK "+json.dumps(result)+"\n"
        self.assertEqual(report.vm_network(header + receipt), result)
        for data in ("", "VM_NETWORK null\n", receipt*2, "VM_NETWORK not-json\n",
                     receipt.replace('"after": 1','"after": 0'),
                     receipt.replace('"untimed_ra": 0','"untimed_ra": 1'),
                     receipt.replace('"untimed_ra": 0','"untimed_ra": false'),
                     receipt.replace('"attempts": 2','"attempts": 1'),
                     receipt.replace('"changed": []','"changed": ["dns"]')):
            self.assertNotEqual(report.vm_network(header + data)["status"], "verified")


    def test_baseline_error_stops_before_starting_any_group(self):
        body = Path(__file__).with_name("accept.sh").read_text()
        start = body[body.index("step=baseline"):body.index("virt=$(systemd-detect-virt")]
        setup = """
set -euo pipefail
stage=$PWD
die() { echo "$*"; exit 1; }
"""
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root/"network_state.py").write_text(
                'print(\'VM_NETWORK {"status":"unavailable","component":"routes-6"}\')\n'
                'raise SystemExit(1)\n')
            result = subprocess.run(["bash"], input=setup+start+"echo UNEXPECTED\n", cwd=tmp,
                                    capture_output=True, text=True, timeout=10)
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertNotIn("UNEXPECTED", result.stdout)
            self.assertEqual(report.vm_network((root/"checks.log").read_text())["component"], "routes-6")

    def test_cleanup_keeps_independent_checks_after_a_network_failure(self):
        body = Path(__file__).with_name("accept.sh").read_text()
        block = body.split("step=cleanup\n", 1)[1].split("step=lab\n", 1)[0]
        block = block.replace("/sys/class/net/", "./")
        setup = r"""
set -eu
initial_security=protected
security_state() { echo "$security"; echo security >> called; }
probe() { echo probe >> called; return "$probe_rc"; }
pass() { echo "PASS $*" >> checks.log; }
probe_rc=$2
security=$3
(exit "$1") &
vm_pid=$!
"""
        for network, state, service, protection, interface in (
                (0, "verified", 0, "protected", False),
                (1, "changed", 0, "protected", False),
                (0, "unavailable", 0, "protected", False),
                (1, "verified", 0, "protected", False),
                (0, "verified", 1, "protected", False),
                (0, "verified", 0, "changed", False),
                (0, "verified", 0, "protected", True),
                (1, "changed", 1, "changed", True)):
            with self.subTest(state=state, service=service, protection=protection, interface=interface), \
                    tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root/"vm-network.log").write_text('VM_NETWORK {"status":"'+state+'"}\n')
                if interface:
                    (root/"sw-vpn0").touch()
                p = subprocess.run(["bash","-s","--",str(network),str(service),protection],
                                   input=setup+block, cwd=tmp, capture_output=True, text=True, timeout=8)
                log = (root/"checks.log").read_text()
                bad = bool(network or state != "verified" or service or protection != "protected" or interface)
                self.assertEqual(p.returncode, int(bad), p.stderr)
                self.assertEqual((root/"called").read_text().splitlines(), ["probe", "security"])
                self.assertEqual("PASS No SplitWay interfaces" in log, not interface)
                self.assertEqual("PASS Installed service ready" in log, service == 0)
                self.assertEqual("PASS AppArmor" in log, protection == "protected")
                self.assertEqual("PASS VM network and service verified" in log, not bad)


class GuiTests(unittest.TestCase):
    def setUp(self):
        # Exercise the actual chooser driver without an X server on the build host.
        with mock.patch.dict(sys.modules,{"dbus":mock.Mock(),"gi.repository":mock.Mock(),"PIL":mock.Mock()}):
            import gui
        self.gui=gui
        gui.app=mock.Mock()
        gui.app.poll.return_value=None
        gui.time=mock.Mock()
        gui.time.monotonic.side_effect=(i/10 for i in range(1000))

    def test_import_needs_both_the_selected_tab_and_its_button(self):
        class Frame:
            button = True
            def __init__(self, file_tab, offset):
                self.file_tab = file_tab
                self.top = (237 if file_tab else 201) + offset
                self.bottom = (482 if file_tab else 518) - offset
            def load(self):
                return self
            def __getitem__(self, point):
                x, y = point
                if not (201 <= x <= 758 and self.top <= y <= self.bottom):
                    return (108, 108, 108)
                if y == self.top+85 and abs(x-(246 if self.file_tab else 360)) < 30:
                    return (245, 180, 0)
                if self.button and 221 <= x <= 372:
                    if self.file_tab and self.top+103 <= y <= self.top+138:
                        return (22, 23, 26)
                    if not self.file_tab and (x == 221 or y in (self.bottom-51, self.bottom-16)):
                        return (22, 23, 26)
                return (255, 255, 255)
        for file_tab in (True, False):
            for offset in (-4, 0, 7):
                frame = Frame(file_tab, offset)
                self.assertIsNone(self.gui.import_controls(frame, not file_tab))
                tab, button = self.gui.import_controls(frame, file_tab)
                self.assertEqual(tab, (246, frame.top+69))
                self.assertEqual(button, (302, frame.top+121 if file_tab else frame.bottom-33))
                frame.button = False
                self.assertIsNone(self.gui.import_controls(frame, file_tab))

    def test_clipboard_import_waits_for_stable_sheet_and_confirms_profile_once(self):
        g = self.gui
        frame = mock.Mock()
        controls = ((246, 268), (302, 485))
        g.screen = mock.Mock(return_value=frame)
        g.import_controls = mock.Mock(side_effect=[controls, None, controls, controls, controls])
        initial = {"Primary": 1, "Backup": 2}
        updated = dict(initial, QAClipboard=3)
        g.tray_items = mock.Mock(side_effect=[{}, initial, initial, updated, updated])
        g.tab_strip = mock.Mock(side_effect=[([], 1), None, ([], 1)])
        g.clipboard_data = mock.MagicMock()
        g.screens = Path("test")
        g.click, g.x, g.run_check = mock.Mock(), mock.Mock(), mock.Mock()
        g.timing["record"] = mock.Mock()
        g.import_clipboard()
        g.x.assert_not_called()
        g.click.assert_called_once_with(302, 485)
        g.clipboard_data.assert_called_once()
        frame.save.assert_called_once_with(g.screens/"12-import-ru.png")
        self.assertEqual(g.tray_items.call_count, 5)
        g.run_check.assert_called_with(True, "imported a new profile from the real desktop clipboard")

    def test_clipboard_does_not_repeat_import_or_accept_a_stale_profile(self):
        g = self.gui
        g.screen = mock.Mock()
        g.import_controls = mock.Mock(return_value=((246, 268), (302, 485)))
        g.tray_items = mock.Mock(return_value={"QAClipboard": 1, "Backup": 2, "Primary": 3})
        g.screens = Path("test")
        g.clipboard_data = mock.MagicMock()
        g.click, g.run_check = mock.Mock(), mock.Mock()
        g.timing["record"] = mock.Mock()
        with self.assertRaisesRegex(RuntimeError, "already present"):
            g.import_clipboard()
        g.click.assert_not_called()
        g.tray_items.return_value = {"Backup": 2, "Primary": 3}
        g.tab_strip = mock.Mock(return_value=([], 1))
        with self.assertRaisesRegex(RuntimeError, "timeout imported"):
            g.import_clipboard()
        g.click.assert_called_once_with(302, 485)
        g.run_check.assert_called_once_with(True, "profile import dialog")

    def test_wayland_keeps_the_verified_frame_and_restarts_after_a_blank_repaint(self):
        g = self.gui
        weston = mock.Mock()
        weston.poll.return_value = None
        def good():
            image = mock.Mock()
            image.getpixel.side_effect = lambda point: (214, 214, 214) if point == (8, 142) else (26, 26, 26)
            return image
        blank, wrong, valid = mock.Mock(), good(), good()
        blank.getpixel.return_value = (255, 255, 255)
        frames = [good(), blank, good(), wrong, good(), valid]
        def strip(image):
            return ([120, 222, 326, 452], 1 if image is wrong else 0)
        def timer(label, seconds):
            clock = mock.Mock()
            if label == "wayland-stable":
                clock.left.side_effect = [.8, 0]
            else:
                clock.left.return_value = 30
            return clock
        with mock.patch.object(g, "screen", side_effect=frames) as read, \
                mock.patch.object(g, "tab_strip", side_effect=strip), \
                mock.patch.object(g, "timer", side_effect=timer), mock.patch.object(g, "run_check") as check:
            self.assertIs(g.wayland_frame(weston), valid)
            self.assertEqual(read.call_count, len(frames))
            check.assert_called_once_with(True, "Wayland status screen rendered")

    def test_wayland_does_not_accept_a_blank_display_or_lost_compositor(self):
        g = self.gui
        weston = mock.Mock()
        weston.poll.return_value = None
        timer = mock.Mock()
        timer.left.side_effect = [2, 1, 0]
        with mock.patch.object(g, "screen"), mock.patch.object(g, "tab_strip", return_value=None), \
                mock.patch.object(g, "timer", return_value=timer), mock.patch.object(g, "run_check") as check:
            with self.assertRaisesRegex(RuntimeError, "timeout Wayland status screen rendered"):
                g.wayland_frame(weston)
            timer.left.side_effect = [2]
            weston.poll.return_value = 1
            with self.assertRaisesRegex(RuntimeError, "compositor exited"):
                g.wayland_frame(weston)
            check.assert_not_called()

    def test_report_rejects_a_large_solid_or_corrupt_image(self):
        decoder = mock.MagicMock()
        image = decoder.open.return_value.__enter__.return_value
        image.size, image.mode, image.n_frames = (960,720), "RGB", 1
        grey = image.convert.return_value
        with tempfile.TemporaryDirectory() as tmp, mock.patch.dict(sys.modules, {"PIL": mock.Mock(Image=decoder)}):
            picture = Path(tmp)/"15-wayland-ru.png"
            picture.write_bytes(b"x" * 3637)
            grey.getextrema.return_value = (255,255)
            grey.histogram.return_value = [960*720]
            self.assertFalse(report.valid_screen(picture))
            grey.getextrema.return_value = (0,255)
            grey.histogram.return_value = [100, 960*720-100]
            self.assertFalse(report.valid_screen(picture))
            grey.histogram.return_value = [32680, 960*720-32680]
            self.assertTrue(report.valid_screen(picture))
            image.verify.side_effect = SyntaxError("bad CRC")
            self.assertFalse(report.valid_screen(picture))

    def test_autostart_requires_the_file_and_the_rendered_switches(self):
        g=self.gui
        pixels={}
        off=((79,84,77),(255,255,255))
        on=((21,23,26),(240,180,0))
        with tempfile.TemporaryDirectory() as tmp,mock.patch.object(g,"screen") as screen,mock.patch.object(g,"tab_strip") as bar:
            config=Path(tmp)
            settings=config/"splitway"/"settings.json"
            settings.parent.mkdir()
            screen.return_value.load.return_value=pixels
            bar.return_value=([],3)
            def save(start,connect,last="primary"):
                settings.write_text(json.dumps({"data":{"startWithWindows":start,
                    "connectOnStart":connect,"lastProfileId":last}}))
            self.assertFalse(g.startup_matches(config,False,False))
            pixels[895,194],pixels[908,194]=off
            pixels[895,258],pixels[908,258]=off
            save(False,False)
            self.assertTrue(g.startup_matches(config,False,False))
            save(True,False)
            self.assertFalse(g.startup_matches(config,True,False))
            pixels[895,194],pixels[908,194]=on
            self.assertTrue(g.startup_matches(config,True,False))
            pixels[895,258],pixels[908,258]=on
            self.assertFalse(g.startup_matches(config,True,True))
            save(True,True,"")
            self.assertFalse(g.startup_matches(config,True,True))
            save(True,True)
            self.assertTrue(g.startup_matches(config,True,True))
            bar.return_value=([],2)
            self.assertFalse(g.startup_matches(config,True,True))

    def test_autostart_does_not_accept_a_wrong_path_or_expose_menu_contents(self):
        g=self.gui
        with mock.patch.object(g,"tray_items") as items,mock.patch.object(g,"source") as source, \
             mock.patch.object(g,"tunnel") as tun,mock.patch.dict(g.timing,{"record":mock.Mock()}):
            items.return_value={"Disconnect":1,"Connected · Primary":1,"private name":1}
            tun.exists.return_value=True
            source.side_effect=["","10.77.0.1","","10.77.0.1","10.77.0.1","10.77.0.1"]
            state=[]
            self.assertFalse(g.primary_ready(state))
            self.assertFalse(g.primary_ready(state))
            g.timing["record"].assert_called_once_with("DIAG tray startup","primary","tun=1","paths=no-reply")
            with self.assertRaisesRegex(RuntimeError,"wrong traffic path"):
                g.primary_ready(state)

    def test_one_click_and_actual_traffic_after_402_second_pause(self):
        g=self.gui
        now=0
        ledger=mock.Mock()
        ledger.read_text.return_value=""
        g.timing["LEDGER"]=ledger
        g.timing["record"]=mock.Mock()
        g.time.monotonic.side_effect=lambda:now
        def advance(delay):
            nonlocal now
            now+=delay
            if delay==.4 and now<1:
                now+=402.1
                ledger.read_text.return_value=f"0.3 {now}\n"
        g.time.sleep.side_effect=advance
        g.run_check=mock.Mock()
        g.tunnel=mock.Mock()
        g.tunnel.exists.return_value=True
        g.source=mock.Mock(side_effect=["203.0.113.12","10.77.0.1","","198.51.100.11"])
        g.menu=mock.Mock()
        g.tray_items=mock.Mock(side_effect=[{"Connected · Primary":1,"Disconnect":1},
            {"Backup":(13,{"enabled":True})},{"Connected · Primary":1},
            {"Connected · Backup":2},{"Connected · Backup":2}])
        self.assertTrue(g.primary_ready())
        g.switch_backup()
        g.menu.return_value.Event.assert_called_once()
        self.assertEqual(g.source.call_args_list,[mock.call("203.0.113.12")]+3*[mock.call("198.51.100.11")])
        self.assertGreater(now,402.1)
        g.run_check.assert_called_with(True,"tray switched to backup")

    def test_switch_needs_a_tunnel_and_the_backup_route(self):
        g=self.gui
        g.timing["record"]=mock.Mock()
        g.tray_select=mock.Mock()
        g.run_check=mock.Mock()
        g.tunnel=mock.Mock()
        g.tunnel.exists.return_value=True
        g.tray_items=lambda:{"Connected · Backup":1}
        g.source=lambda ip:"10.77.0.1"
        with self.assertRaisesRegex(RuntimeError,"wrong traffic path"):
            g.switch_backup()
        g.tunnel.exists.return_value=False
        g.source=lambda ip:ip
        with self.assertRaisesRegex(RuntimeError,"timeout tray switched"):
            g.switch_backup()
        self.assertEqual(g.tray_select.call_count,2)
        g.run_check.assert_not_called()

    def test_late_answer_without_observed_pause_cannot_pass(self):
        g=self.gui
        g.timing["LEDGER"]=mock.Mock()
        g.timing["LEDGER"].read_text.return_value=""
        g.time.monotonic.side_effect=[0,.1,46,46.5]
        g.run_check=mock.Mock()
        with self.assertRaisesRegex(RuntimeError,"timeout late"):
            g.wait("late",lambda:True,45)
        g.run_check.assert_not_called()

    def test_interrupted_event_still_requires_postcondition_and_is_not_repeated(self):
        g=self.gui
        class NoReply(Exception):
            def get_dbus_name(self):
                return "org.freedesktop.DBus.Error.NoReply"
        g.dbus.DBusException=NoReply
        g.run_check=mock.Mock()
        g.tray_items=mock.Mock(return_value={"Backup":(13,{})})
        g.menu=mock.Mock()
        g.menu.return_value.Event.side_effect=NoReply()
        g.timing["LEDGER"]=mock.Mock()
        g.timing["LEDGER"].read_text.return_value=".5 60.5\n"
        g.time.monotonic.side_effect=[0,.1,.2,.3,60.6,60.6,60.7,60.8,61,106,106]
        with self.assertRaisesRegex(RuntimeError,"timeout tray switched"):
            g.switch_backup()
        g.menu.return_value.Event.assert_called_once()
        g.run_check.assert_called_once_with(True,"tray action available Backup")
        g.time.monotonic.side_effect=[0,.1,.2,.3,7.4,7.4]
        g.timing["LEDGER"].read_text.return_value=""
        with self.assertRaises(NoReply):
            g.tray_select("Backup")

    def test_waits_for_the_original_parent_after_x11_unmaps_a_dialog(self):
        g=self.gui
        g.x=mock.Mock(side_effect=[subprocess.CalledProcessError(1,["xdotool"]),"","777","42\n73"])
        self.assertEqual(g.windows("42"),{"42","73"})
        self.assertEqual(g.x.call_count,4)

    def test_tab_labels_move_between_languages_and_modals_have_no_active_tab(self):
        class Frame:
            def __init__(self,labels,active):
                self.labels=labels
                self.active=active
            def load(self):
                return self
            def __getitem__(self,point):
                x,y=point
                for i,(start,stop) in enumerate([(25,88),*self.labels]):
                    if start<=x<=stop:
                        if 15<=y<=31:
                            return (166,170,163)
                        if y==46 and i-1 in self.active:
                            return (240,180,0)
                return (21,23,26)
        for labels in [[(128,170),(201,247),(278,311),(341,392)],
                       [(128,203),(234,294),(325,381),(413,483)]]:
            for i in range(4):
                centers,active=self.gui.tab_strip(Frame(labels,{i}))
                self.assertEqual(active,i)
                self.assertEqual(centers,[(a+b)//2 for a,b in labels])
            self.assertIsNone(self.gui.tab_strip(Frame(labels,set())))
            self.assertIsNone(self.gui.tab_strip(Frame(labels,{1,2})))
            self.assertIsNone(self.gui.tab_strip(Frame(labels[:2],{1})))

    def test_tab_recovery_targets_the_destination_without_repeating_the_key(self):
        g=self.gui
        centers=[149,224,294,366]
        g.click=mock.Mock()
        g.x=mock.Mock()
        g.run_check=mock.Mock()
        g.screen=mock.Mock()
        g.changed=lambda *_:True
        g.tab_strip=lambda frame:(centers,0 if g.click.call_count<2 else 1)
        self.assertFalse(g.open_tab(1,"profiles",arrow=True))
        self.assertEqual(g.click.call_args_list,[mock.call(149,22),mock.call(224,22)])
        self.assertEqual(g.x.call_count,1)
        g.run_check.assert_called_once_with(True,"opened profiles")
        g.tab_strip=mock.Mock(side_effect=[(centers,1),(centers,0)])
        with self.assertRaisesRegex(RuntimeError,"unexpected navigation"):
            g.open_tab(2,"rules",arrow=True)
        self.assertEqual(g.x.call_count,2)

    def test_screen_updates_alone_cannot_confirm_navigation(self):
        g=self.gui
        g.tab_strip=lambda frame:([149,224,294,366],0)
        g.screen=mock.Mock()
        g.click=mock.Mock()
        g.run_check=mock.Mock()
        g.changed=lambda *_:True
        with self.assertRaisesRegex(RuntimeError,"timeout opened"):
            g.open_tab(1,"profiles")
        self.assertEqual(g.click.call_args_list,2*[mock.call(224,22)])
        g.run_check.assert_not_called()

    def test_expired_qr_needs_visible_lifetime_pause_and_exact_test_output(self):
        g=self.gui
        start="=== RUN   TestUbuntuNativeQR\n"
        expired=start+"    lab_linux_test.go:126: native viewer did not finish\n--- FAIL: TestUbuntuNativeQR (100.88s)\nFAIL\n"
        closed=start+"--- PASS: TestUbuntuNativeQR (63.01s)\nPASS\n"
        self.assertTrue(g.qr_expired(expired,1,97,96))
        self.assertTrue(g.qr_expired(closed,0,61,55))
        for log,code,age,lost in [(expired,1,96,0),(expired,1,68,67),(closed,0,57,56),
                                  (closed,0,75,30),(expired,2,97,96),(expired,1,97,101),
                                  (expired.replace("native viewer did not finish","share approval reused"),1,97,96),
                                  (expired+"panic: error\n",1,97,96)]:
            with self.subTest(exit=code,age=age,lost=lost):
                self.assertFalse(g.qr_expired(log,code,age,lost))

    def test_renewed_qr_requires_a_fresh_decode_and_escape(self):
        g=self.gui
        log=b"=== RUN   TestUbuntuNativeQR\n--- PASS: TestUbuntuNativeQR (63.01s)\nPASS\n"
        def fake_process(*args,stdout,**kw):
            stdout.write(log)
            return mock.Mock()
        g.subprocess=mock.Mock()
        g.subprocess.Popen.side_effect=fake_process
        g.child_exit=mock.Mock(return_value=0)
        g.run_check=mock.Mock()
        g.timing["record"]=mock.Mock()
        stale=(False,61,55)
        with tempfile.TemporaryDirectory() as where:
            g.frames=Path(where)
            g.scan_qr=mock.Mock(side_effect=[stale,stale])
            with self.assertRaisesRegex(RuntimeError,"did not close"):
                g.verify_qr()
            self.assertEqual(g.scan_qr.call_count,2)
            g.run_check.assert_not_called()
            g.scan_qr=mock.Mock(side_effect=[stale,(True,0,0)])
            g.verify_qr()
            self.assertEqual(g.scan_qr.call_count,2)
            g.run_check.assert_called_once_with(True,"native QR decoded and closed with Escape")
            g.scan_qr=mock.Mock(side_effect=RuntimeError("unexpected QR payload"))
            with self.assertRaisesRegex(RuntimeError,"unexpected QR payload"):
                g.verify_qr()
            g.scan_qr.assert_called_once()

    def test_missing_parent_and_x11_failures_do_not_count_as_acceptance(self):
        g=self.gui
        g.x=mock.Mock(return_value="73")
        with self.assertRaisesRegex(RuntimeError,"no stable X11"):
            g.windows("42")
        g.x.side_effect=subprocess.CalledProcessError(2,["xdotool"])
        with self.assertRaises(subprocess.CalledProcessError):
            g.windows("42")
        g.app.poll.return_value=1
        with self.assertRaisesRegex(RuntimeError,"desktop process exited"):
            g.windows("42")

    def test_dismissed_dialog_alone_cannot_confirm_import(self):
        g=self.gui
        submitted=False
        def fake(*args):
            nonlocal submitted
            if args[0]=="search":
                return "42" if submitted else "42\n73"
            if args[0]=="getwindowfocus":
                return "73"
            if args[-1]=="Return":
                submitted=True
        g.x=fake
        g.tray_items=lambda:{}
        g.selection_matches=lambda name,content:name=="primary" and content==b"/test.conf"
        g.run_check=mock.Mock()
        with self.assertRaisesRegex(RuntimeError,"timeout imported WireGuard"):
            g.choose_file("42","73",Path("/test.conf"))
        self.assertTrue(submitted)
        g.run_check.assert_called_once_with(True,"native chooser path verified")


class TimingTests(unittest.TestCase):
    def test_removed_dns_link_is_never_an_accepted_snapshot(self):
        error="Failed to get link data for 4: Unknown object '/org/freedesktop/resolve1/link/_34'.\n"
        def result(rc,msg):
            return subprocess.CompletedProcess(["resolvectl","dns"],rc,"Global:\n",msg)
        with mock.patch.object(clock_guard,"command") as command,mock.patch.object(clock_guard,"record") as notice:
            command.side_effect=[result(1,error),result(0,""),result(1,error.replace("4:","14:")),
                                 result(1,"Access denied"),result(1,error+"Other failure\n"),result(2,error)]
            self.assertIsNone(clock_guard.resolved_snapshot("dns"))
            self.assertEqual(clock_guard.resolved_snapshot("dns"),"Global:")
            for _ in range(4):
                with self.assertRaises(subprocess.CalledProcessError):
                    clock_guard.resolved_snapshot("domain")
            notice.assert_called_once_with("DIAG resolved link disappeared during","dns")

    def test_independent_observer_only_credits_overlapping_pauses_once(self):
        clock=mock.Mock()
        observer=mock.Mock()
        observer.read_text.side_effect=["", "1 8\n10.4 412.4\n10.4 412.4\n",
                                        "1 8\n10.4 412.4\n413.4 713.4\n"]
        clock.monotonic.side_effect=[10,412.5,412.55,713.5,713.5]
        budget=clock_guard.Budget("gui",45,observer=observer,clock=clock)
        self.assertAlmostEqual(budget.left(),44.45)
        clock.sleep.assert_called_once_with(.05)
        self.assertEqual(budget.left(),0)
        self.assertEqual(budget.reserve,0)

    def test_missing_stale_late_and_invalid_measurements_never_extend_deadline(self):
        for value in ("","0 9\n","56 300\n","12 3\n","9 inf\n","abc\n",None):
            with self.subTest(value=value):
                clock=mock.Mock()
                observer=mock.Mock()
                observer.read_text.return_value=value
                if value is None:
                    observer.read_text.side_effect=FileNotFoundError()
                clock.monotonic.side_effect=[10,200,200]
                budget=clock_guard.Budget("gui",45,observer=observer,clock=clock)
                self.assertEqual(budget.left(),0)
                self.assertEqual(budget.reserve,clock_guard.MAX_PAUSE)

    def test_multiple_independent_pauses_in_one_group(self):
        clock=mock.Mock()
        clock.monotonic.side_effect=[0,260.4,290.2,765.5,819.9,820.9]
        b=clock_guard.Budget("group-protocols",840,clock=clock,allowance=clock_guard.GROUP_PAUSE)
        for remaining in (839.8,839.6,839.4,839.2,838.2):
            self.assertAlmostEqual(b.left(),remaining)

    def test_deadlines_charge_active_time_and_cap_lost_time(self):
        with mock.patch.object(clock_guard.time,"monotonic",
                               side_effect=[0,.2,24.9,206.1,315.8,459.3,800,819,824]):
            budget=clock_guard.Budget("stress",20)
            self.assertAlmostEqual(budget.left(),19.8)
            for remaining in (19.6,19.4,19.2,19.0):
                self.assertAlmostEqual(budget.left(),remaining)
            self.assertEqual(budget.left(),0)
            self.assertEqual(budget.reserve,0)
            self.assertEqual(budget.left(),0)
            self.assertEqual(budget.left(),0)
        with mock.patch.object(clock_guard.time,"monotonic",side_effect=[0,1.1,182]):
            budget=clock_guard.Budget("expired",1)
            self.assertEqual(budget.left(),0)
            self.assertEqual(budget.left(),0)

    def test_intermediate_frames_never_extend_the_budget(self):
        reader,writer=socket.socketpair()
        with reader,writer:
            reader.settimeout(4)
            stream=clock_guard.Replies(reader)
            writer.sendall(b'{"state":"Delay"}\n{"state":"Connected"}\n')
            with mock.patch.object(clock_guard.time,"monotonic",side_effect=[0,.1,.4,1.1]):
                deadline=clock_guard.Budget("connect",1)
                self.assertEqual(stream.read(deadline)["state"],"Delay")
                with self.assertRaises(TimeoutError):
                    stream.read(deadline)
            self.assertEqual(reader.gettimeout(),4)
            self.assertEqual(stream.read(clock_guard.Budget("second",1))["state"],"Connected")

    def test_partial_ipc_frame_survives_driver_pause(self):
        reader,writer=socket.socketpair()
        with reader,writer:
            stream=clock_guard.Replies(reader)
            def receive(read,*_):
                writer.sendall(next(data))
                return read,[],[]
            data=iter([b'{"state":"Con',b'nected"}\n'])
            with mock.patch.object(clock_guard.select,"select",side_effect=receive), \
                 mock.patch.object(clock_guard.time,"monotonic",side_effect=[0,.2,179.6,179.8]):
                deadline=clock_guard.Budget("connect",90)
                self.assertEqual(stream.read(deadline),{"state":"Connected"})
                self.assertAlmostEqual(deadline.reserve,420.8)

    def test_reject_partial_oversized_and_invalid_frames(self):
        for data in (b'{',b'[]\n',b'not-json\n',b' '*65536+b'{}\n'):
            reader,writer=socket.socketpair()
            with self.subTest(size=len(data)),reader,writer:
                # macOS can have a small AF_UNIX buffer.
                stream=clock_guard.Replies(reader)
                stream.buffer.extend(data)
                writer.close()
                with self.assertRaises((ValueError,ConnectionError)):
                    stream.read(clock_guard.Budget("connect",1))

    def test_active_timeout_and_child_error_are_failures(self):
        with self.assertRaises(TimeoutError):
            clock_guard.run_test("hung",.02,[sys.executable,"-c","import time;time.sleep(10)"])
        self.assertEqual(clock_guard.run_test("bad",2,[sys.executable,"-c","raise SystemExit(4)"]),4)

    def test_command_timeout_waits_for_the_same_child(self):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/"count"
            command=[sys.executable,"-c",
                     "import sys,time;f=open(sys.argv[1],'a');f.write('once');f.close();"
                     "text=sys.stdin.read();time.sleep(.4);print(text)",str(path)]
            self.assertEqual(clock_guard.output(command,3,input="hello"),"hello")
            self.assertEqual(path.read_text(),"once")
        with self.assertRaises(subprocess.CalledProcessError):
            clock_guard.output([sys.executable,"-c","raise SystemExit(2)"],2)
        with self.assertRaises(TimeoutError):
            clock_guard.output([sys.executable,"-c","import time;time.sleep(5)"],.03)

    def test_incomplete_or_failed_evidence_never_passes(self):
        cases=TRAY_EVIDENCE+"\n".join(f"CLIENT {case} {event}" for case in report.CLIENT_CASES for event in ("begin","complete"))
        groups={key:{"status":"PASS","checks":minimum,"confirmed_blocks":report.MIN_BLOCKS.get(key,0)}
                for key,minimum in report.MIN_CHECKS.items()}
        receipts=[f"    --- PASS: {suite}/{name} (0.01s)" for suite,names in report.REQUIRED_CASES.items() for name in names]
        cases+="\n"+"\n".join(receipts)
        tests=[f"Test{i}" for i in range(62)]
        self.assertEqual(report.coverage(cases,groups,tests),[])
        for receipt in receipts:
            name=receipt.split()[2]
            for bad in ("PREVIOUS "+receipt,receipt+"\n"+receipt,""):
                self.assertIn(name,report.coverage(cases.replace(receipt,bad),groups,tests))
        for fault in ("FAIL client delay","--- FAIL: TestUbuntuClient","--- SKIP: TestUbuntuDelay",
                      "    --- SKIP: TestProtectedStopRequiresConfirmation/disconnect",
                      "panic: timeout","TIMEOUT desktop active deadline","Traceback (most recent call last):"):
            self.assertIn("failed check",report.coverage(cases+"\n"+fault,groups,tests))
        self.assertIn("client switch",report.coverage(cases.replace("CLIENT switch complete",""),groups,tests))
        self.assertIn("incomplete test suite",report.coverage(cases,groups,tests[:-1]+[tests[0]]))
        groups["faults"]["checks"]-=1
        self.assertIn("faults",report.coverage(cases,groups,tests))

    def test_tray_receipt_is_required_exactly_once_in_the_final_attempt(self):
        self.assertTrue(report.tray_verified(TRAY_EVIDENCE))
        for before,after in [("tun=1","tun=0"),("path=vpn","path=direct"),
                             ("DIAG tray","PREVIOUS DIAG tray"),("Backup\n","Backup\nPASS GUI tray action available Backup\n"),
                             ("DIAG tray","END desktop 1\nDIAG tray")]:
            with self.subTest(change=after):
                self.assertFalse(report.tray_verified(TRAY_EVIDENCE.replace(before,after)))

    def test_partial_tray_run_after_pause_is_never_replayed(self):
        body=("PASS GUI tray action available Backup\nDIAG desktop scheduling gap seconds 402.1\n"
              "PAUSE gui-tray-switch 401991\nDIAG tray switch primary tun=1 path=pending\n"
              "RuntimeError: timeout tray switched to backup\nDIAG desktop desktop-connect "+snapshot()+"\n"
              "RuntimeError: independent desktop and notification flows\nGROUP desktop PARTIAL 4\n"
              "OUTER desktop max_pause_ms=401992 steal_ms=0 drift_ms=5\n")
        self.assertFalse(clock_guard.interrupted("desktop",body))
        log="START desktop\n"+body+"END desktop 1\n"
        row=report.results(log)["desktop"]
        self.assertEqual(row["pause_adjustments"],[{"operation":"gui-tray-switch","milliseconds":401991}])
        self.assertFalse(row["replayed"])
        self.assertEqual(row["status"],"FAIL")
        self.assertIn("timeout tray switched",row["detail"])

    def test_binary_input_stays_intact_when_a_child_needs_several_polls(self):
        data=bytes(range(256))*2048
        code=("import sys,time;time.sleep(.32);"
              "sys.stdout.buffer.write(sys.stdin.buffer.read());sys.exit(4)")
        result=clock_guard.command([sys.executable,"-c",code],clock_guard.Budget("gui-decode",5),
                                   input=data,stdout=subprocess.PIPE)
        self.assertEqual(result.returncode,4)
        self.assertEqual(result.stdout,data)

    def test_deadline_is_not_reset_by_a_second_pause(self):
        now=mock.Mock()
        observer=mock.Mock()
        observer.read_text.return_value="2 12\n14 23\n"
        now.monotonic.side_effect=[0,12,12,23,23,24]
        deadline=clock_guard.Budget("gui-tray-switch",5,clock=now,observer=observer)
        self.assertEqual(deadline.left(),3)
        self.assertEqual(deadline.left(),1)
        self.assertEqual(deadline.left(),0)

    def test_observer_delay_does_not_cancel_the_remaining_active_time(self):
        now=mock.Mock()
        now.monotonic.side_effect=[0,401.1,401.25,401.5]
        observer=mock.Mock()
        observer.read_text.side_effect=["","","","0.1 401.1\n"]
        deadline=clock_guard.Budget("gui-chooser",1.5,observer=observer,clock=now)
        self.assertAlmostEqual(deadline.left(),1.25)
        self.assertAlmostEqual(deadline.left(),1)
        self.assertEqual(now.sleep.call_count,3)

    def test_report_counts_each_pause_once_including_an_interrupted_attempt(self):
        data=("START desktop\nPAUSE group-desktop 401993\nPAUSE gui-tray-switch 402000\n"
              "METRICS desktop pauses=1 paused_ms=401991\nOUTER desktop max_pause_ms=401992\nEND desktop 1\n"
              "START protocols\nMETRICS protocols pauses=4 paused_ms=819409\nEND protocols 0\n"
              "START resume\nMETRICS resume pauses=1 paused_ms=149079\nEND resume 0\n"
              "START faults\nPREVIOUS METRICS faults pauses=2 paused_ms=229023\n"
              "REPLAY faults scheduling-pause\nMETRICS faults pauses=0 paused_ms=0\nEND faults 0\n")
        self.assertEqual(report.pauses(report.results(data)),dict(pauses=8,paused_ms=1599502))

    def test_blocked_paths_require_independent_confirmation(self):
        for key,n in report.MIN_BLOCKS.items():
            with self.subTest(group=key):
                attempts="PASS isolated request expected=blocked observed=blocked\n"*n
                marker=f"RECEIPTS {key} confirmed blocks {n}\n"
                def row(proof):
                    return report.results(f"START {key}\n"+attempts+proof+
                                          f"GROUP {key} PASS 500\nEND {key} 0\n")[key]
                self.assertEqual(row(marker)["confirmed_blocks"],n)
                for bad in ("","PREVIOUS "+marker,marker*2,marker.replace(str(n),"0"),
                            marker.replace(str(n),str(n+1)),marker.replace(key,"client")):
                    groups=report.results("")
                    groups[key]=row(bad)
                    self.assertIn(key+" route receipts",report.coverage("",groups,[]))
                if key=="resume":
                    retry="RETRY VLESS VERIFY_FAILED\n"
                    self.assertEqual(row(retry+marker)["confirmed_blocks"],0)
                    self.assertEqual(row(retry+marker.replace(str(n),str(n+2)))["confirmed_blocks"],n+2)

    def test_report_preserves_the_first_failure_after_later_checks(self):
        lines=["START client","PAUSE switch 181000","--- FAIL: TestUbuntuClient (242s)"]+["PASS another"]*30
        log="\n".join(lines+["GROUP client PARTIAL 11","END client 1"])
        row=report.results(log)["client"]
        self.assertIn("TestUbuntuClient",row["detail"])
        self.assertEqual(row["pause_adjustments"],[{"operation":"switch","milliseconds":181000}])
        self.assertEqual(row["status"],"FAIL")

    def test_failure_does_not_skip_other_client_cases(self):
        calls=[]
        def fake(label,seconds,command):
            calls.append((label,command[-1]))
            return int(label=="delay")
        with mock.patch.object(clock_guard.os,"geteuid",return_value=1000), \
             mock.patch.object(clock_guard,"run_test",side_effect=fake):
            self.assertEqual(clock_guard.desktop_tests(),1)
        self.assertEqual([label for label,_ in calls],["contracts","delay","switch","presets"])
        for label,name in calls[1:]:
            self.assertIn(name.split("^")[1].rstrip("$"),calls[0][1])
        with mock.patch.object(clock_guard.os,"geteuid",return_value=0):
            with self.assertRaises(SystemExit):
                clock_guard.desktop_tests()

class GroupTests(unittest.TestCase):
    def test_only_a_protected_interrupted_start_is_replayed(self):
        self.assertTrue(clock_guard.interrupted("protocols",paused_connect()))
        self.assertFalse(clock_guard.interrupted("protocols",paused_connect().replace("10394","120")))
        self.assertFalse(clock_guard.interrupted("protocols",paused_connect().split("OUTER")[0]))
        twice=paused_connect(verification_stages=["recheck-timeout"]).replace(
            "gap seconds 10.5\n","gap seconds 10.5\nDIAG protocols scheduling gap seconds 5.8\n")
        self.assertTrue(clock_guard.interrupted("protocols",twice))
        self.assertFalse(clock_guard.interrupted("protocols",twice.replace("recheck-timeout","tun")))
        self.assertFalse(clock_guard.interrupted("protocols",twice.replace("recheck-timeout","policy-rules")))
        for state in (dict(guard=False),dict(dns_packets=[0,1]),dict(rules_restored=False),
                      dict(domains_restored=False),dict(dns_restored=False),dict(tun=True),
                      dict(native=True),dict(busy_tables=["-6/2322"]),dict(relay=1),
                      dict(daemon=0),dict(fixtures=1),dict(verification_stages=[]),
                      dict(verification_stages=["policy-read-timeout","policy-rules"]),
                      dict(verification_stages=["firewall"]),dict(verification_stages=["relay-dns"]),
                      dict(verification_stages=["route-cleanup"]),
                      dict(verification_stages=["resolved-pending"]),dict(verification_stages=["resolved-dns"])):
            with self.subTest(state=state):
                self.assertFalse(clock_guard.interrupted("protocols",paused_connect(**state)))
        for old,new in (("gap seconds 10.5","gap seconds 4.9"),("10.5s","2.1s"),
                        ("10.5\n","10.5\nRUN another case\n"),("blacklist VERIFY","off VERIFY"),
                        ("VERIFY_FAILED","AUTH_FAILED"),(snapshot(),"{bad}"),("GROUP","--- FAIL: Test\nGROUP"),
                        ("GROUP","FAIL leak\nGROUP"),("GROUP","GROUP protocols PASS 4\nGROUP"),
                        ("GROUP","PermissionError: test\nGROUP")):
            with self.subTest(old=old,new=new):
                self.assertFalse(clock_guard.interrupted("protocols",paused_connect().replace(old,new)))

    def test_desktop_and_relay_timeout_evidence(self):
        gui=("DIAG desktop scheduling gap seconds 14.8\nPASS GUI Connect created the TUN\n"
             "RuntimeError: timeout actual VPN and direct paths\nDIAG desktop desktop-connect "+snapshot()+"\n"
             "RuntimeError: independent desktop and notification flows\nGROUP desktop PARTIAL 4\n"
             "OUTER desktop max_pause_ms=14700\n")
        self.assertTrue(clock_guard.interrupted("desktop",gui))
        self.assertFalse(clock_guard.interrupted("desktop",gui.replace(snapshot(),snapshot(guard=False))))
        self.assertFalse(clock_guard.interrupted("desktop",gui.replace("timeout actual","timeout unrelated")))
        relay=("DIAG client scheduling gap seconds 72.2\nTIMEOUT client relay-start\n"
               "RuntimeError: local multi-protocol relay running\nGROUP client PARTIAL 2\nOUTER client max_pause_ms=72100\n")
        self.assertTrue(clock_guard.interrupted("client",relay))
        self.assertFalse(clock_guard.interrupted("client",relay.replace("TIMEOUT","EXIT")))
        service=("DIAG protocols scheduling gap seconds 102.3\nTIMEOUT protocols service-socket\n"
                 "RuntimeError: activated private service socket\nGROUP protocols PARTIAL 3\nOUTER protocols max_pause_ms=102000\n")
        self.assertTrue(clock_guard.interrupted("protocols",service))
        attempt="PASS activated private service socket\n"+service
        self.assertFalse(clock_guard.interrupted("protocols",attempt))
        self.assertFalse(clock_guard.interrupted("protocols",service.replace("TIMEOUT","EXIT")))

    def test_replay_restarts_the_whole_group_exactly_once(self):
        script=Path(__file__).with_name("accept.sh").read_text(encoding="utf-8")
        loop=script[script.index("progress() {"):script.index("echo '[5/5]")]
        stub=r"""
set -Eeuo pipefail
uid=1000
report=$PWD
stage=$PWD
readlink() { printf 'private'; }
python3() {
    if [[ $4 = observe ]]; then cat; else command python3 "$@"; fi
}
timeout() {
    local group=${!#}
    echo "$group $SW_TRIAL" >> attempts
    if [[ $group == protocols && ( $SW_TRIAL = 1 || $repeat = 1 ) ]]; then
        echo 'PASS incomplete attempt'
        cat interrupted.log
        return 1
    fi
    echo "GROUP $group PASS 12"
    echo "METRICS $group max_pause_ms=4"
}
"""
        for repeat in (0,1):
            with self.subTest(repeat=repeat), tempfile.TemporaryDirectory() as tmp:
                root=Path(tmp)
                shutil.copyfile(clock_guard.__file__,root/"clock_guard.py")
                (root/"interrupted.log").write_text(paused_connect(),encoding="utf-8")
                code=f"repeat={repeat}\n"+stub+loop+'exit "$lab_rc"\n'
                result=subprocess.run(["bash"],input=code,cwd=tmp,capture_output=True,text=True,timeout=10)
                self.assertEqual(result.returncode,repeat,result.stderr)
                lines=(root/"attempts").read_text().splitlines()
                self.assertEqual(lines,["desktop 1","client 1","protocols 1","protocols 2","resume 1","faults 1"])
                log=(root/"checks.log").read_text()
                row=report.results(log)["protocols"]
                self.assertTrue(row["replayed"])
                self.assertEqual(row["first_attempt"]["max_pause_ms"],10400)
                self.assertIn("max_pause_ms",row["first_outside"])
                self.assertEqual(row["status"],"FAIL" if repeat else "PASS")
                self.assertEqual(row["checks"],27 if repeat else 12)
                self.assertEqual(log.count("PREVIOUS PASS incomplete attempt"),1)
                if not repeat:
                    self.assertNotIn("\nPASS incomplete attempt",log)
                    self.assertEqual(row["metrics"]["max_pause_ms"],4)

    def test_group_metrics_do_not_replace_results(self):
        data=("START client\nBEGIN client\nGROUP client PARTIAL 1\n"
              "METRICS client seconds=335 max_pause_ms=212000 min_memory_mib=380\n"
              "END client 1\nSTART protocols\nGROUP protocols PASS 4\n"
              "METRICS protocols seconds=45 min_memory_mib=512\nEND protocols 0\n")
        groups=report.results(data)
        self.assertEqual(groups["client"]["status"],"FAIL")
        self.assertEqual(groups["client"]["metrics"]["max_pause_ms"],212000)
        self.assertEqual(groups["protocols"]["status"],"PASS")
        self.assertEqual(groups["protocols"]["metrics"]["seconds"],45)
        self.assertEqual(groups["desktop"]["metrics"],{})

    def test_completed_rechecks_keep_independent_clock_data(self):
        body=("START desktop\nPREVIOUS RESTARTED desktop 2\nRESAMPLED desktop 2\nRESTARTED desktop 1\nGROUP desktop PASS 8\n"
              "METRICS desktop seconds=75 max_pause_ms=14700 suspended_ms=0\n"
              "OUTER desktop max_pause_ms=53 steal_ms=45 drift_ms=-3\nEND desktop 0\n")
        row=report.results(body)["desktop"]
        self.assertEqual(row["resampled"],2)
        self.assertEqual(row["policy_restarts"],1)
        self.assertEqual(row["metrics"]["max_pause_ms"],14700)
        self.assertEqual(row["outside"],dict(max_pause_ms=53,steal_ms=45,drift_ms=-3))
        self.assertEqual(row["status"],"PASS")
        self.assertFalse(row["replayed"])
        self.assertEqual(report.results(body.replace("GROUP desktop PASS","GROUP desktop PARTIAL"))["desktop"]["status"],"FAIL")

    def test_isolation_and_exit_status(self):
        # Exercise the actual dispatch loop with a stub for timeout/unshare.
        # Neither the installer nor a network command runs during these tests.
        script = Path(__file__).with_name("accept.sh").read_text(encoding="utf-8")
        loop = script[script.index("progress() {"):script.index("echo '[5/5]")]
        stub = r"""
set -Eeuo pipefail
uid=1000
report=$PWD
stage=$PWD
readlink() { printf 'private'; }
timeout() {
    local group=${!#}
    printf 'BEGIN %s\n' "$group"
    if [[ $group == "$broken" ]]; then
        case "$failure" in
            missing) return 0 ;;
            timeout) return 124 ;;
            verify) echo 'RuntimeError: connect off VERIFY_FAILED'
                    echo "GROUP $group PARTIAL 22"
                    return 1 ;;
            read) echo 'TimeoutError: timed out'
                  echo "GROUP $group PARTIAL 39"
                  return 1 ;;
        esac
    fi
    echo "GROUP $group PASS 12"
}
"""
        for broken in (*report.GROUPS, "none"):
            for failure in ("missing", "timeout", "verify", "read"):
                with self.subTest(group=broken, failure=failure), tempfile.TemporaryDirectory() as tmp:
                    shutil.copyfile(clock_guard.__file__,Path(tmp)/"clock_guard.py")
                    code = f"broken={broken}\nfailure={failure}\n" + stub + loop + 'exit "$lab_rc"\n'
                    result = subprocess.run(
                        ["bash"], input=code, cwd=tmp, capture_output=True, text=True, timeout=10
                    )
                    self.assertEqual(result.returncode, int(broken != "none"), result.stderr)
                    log = (Path(tmp) / "checks.log").read_text(encoding="utf-8")
                    groups = report.results(log)
                    self.assertEqual(log.count("START "), len(groups))
                    self.assertEqual(log.count("END "), len(groups))
                    for name, row in groups.items():
                        if name != broken:
                            self.assertEqual(row["status"], "PASS")
                            self.assertEqual(row["checks"], 12)
                            continue
                        self.assertEqual(row["status"], "FAIL")
                        self.assertEqual(row["checks"], {"verify": 22, "read": 39}.get(failure, 0))
                        if failure == "timeout":
                            self.assertEqual(row["exit"], "124")
                        if failure == "verify":
                            self.assertIn("VERIFY_FAILED", row["detail"])
                        if failure == "read":
                            self.assertIn("TimeoutError", row["detail"])

    def test_unreached_groups_are_distinct_from_failed_groups(self):
        results = report.results("START desktop\nBEGIN desktop\nTraceback (most recent call last):\n")
        self.assertEqual(results["desktop"]["status"], "FAIL")
        for group in ("protocols", "resume", "faults"):
            self.assertEqual(results[group]["status"], "NOT_RUN")

    def test_retry_is_visible_even_on_success(self):
        log = ("START resume\nBEGIN resume\nRETRY VLESS VERIFY_FAILED\n"
               "GROUP resume PASS 47\nEND resume 0\n")
        row = report.results(log)["resume"]
        self.assertEqual(row["retries"], ["VLESS VERIFY_FAILED"])
        self.assertEqual(row["status"], "PASS")
        for error in ("FAIL guard", "Traceback (most recent call last):", "--- SKIP: Test"):
            self.assertEqual(report.results(log.replace("RETRY", error + "\nRETRY"))["resume"]["status"], "FAIL")


if __name__ == "__main__":
    unittest.main()
