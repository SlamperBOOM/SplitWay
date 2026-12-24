"""Observe guest scheduling from outside the lab and classify interrupted runs."""
import json
import math
import os
import re
import select
import subprocess
import sys
import tempfile
import time
from pathlib import Path

# Only these diagnostics explicitly indicate an expired read, not an
# incompatible rule, a negative DNS response, or a failed firewall check.
EXPIRED={"policy-read-timeout","route-timeout","resolved-timeout",
         "startup-timeout","recheck-timeout"}

# Poll the driver independently of the program under test. Only a gap in
# the driver itself can consume this allowance. Data, progress messages and
# repeated heartbeat frames never renew an operation's deadline.
POLL=.2
MAX_PAUSE=600
GROUP_PAUSE=1200
LEDGER=Path("/run/qa-pauses")

def record(*fields):
    # On resume several processes can emit diagnostics in the same tick.
    # Keep each short record in one write to the shared pipe.
    sys.stdout.write(" ".join(map(str,fields))+"\n")
    sys.stdout.flush()

class Budget:
    def __init__(self,label,seconds,*,observer=None,clock=time,allowance=MAX_PAUSE):
        self.label=label
        self.observer=observer
        self.clock=clock
        self.last=clock.monotonic()
        self.end=self.last+seconds
        self.reserve=allowance

    def observed_gap(self,now):
        # GUI predicates can block in D-Bus or in a child. Only forgive
        # time also missed by the independent heartbeat in isolated.sh.
        # Either process can be scheduled first after thawing.
        for attempt in range(11):
            cursor=self.last
            credit=0
            try:
                for line in self.observer.read_text(encoding="ascii").splitlines():
                    start,stop=map(float,line.split())
                    if not (0<=start<stop and math.isfinite(stop)):
                        return 0
                    start=max(start,cursor)
                    stop=min(stop,now)
                    if start<stop and start<self.end+credit:
                        credit+=stop-start
                        cursor=stop
            except (OSError,ValueError):
                return 0
            if credit or attempt==10:
                return credit
            self.clock.sleep(.05)

    def left(self):
        now=self.clock.monotonic()
        gap=now-self.last
        if gap>=5 and self.last<self.end and self.reserve:
            lost=gap-POLL if self.observer is None else self.observed_gap(now)
            credit=min(self.reserve,lost)
            if credit:
                self.end+=credit
                self.reserve-=credit
                record("PAUSE",self.label,round(credit*1000))
            if self.observer is not None:
                now=self.clock.monotonic()
        self.last=now
        return max(0,self.end-now)

class Replies:
    """Bounded newline-delimited IPC. Keep read-ahead across messages."""
    def __init__(self,conn):
        self.conn=conn
        self.buffer=bytearray()

    def read(self,budget):
        conn=self.conn
        original=conn.gettimeout()
        try:
            conn.setblocking(False)
            while True:
                left=budget.left()
                if not left:
                    raise TimeoutError("service reply deadline")
                pos=self.buffer.find(b"\n")
                if pos>=65536:
                    raise ValueError("oversized IPC reply")
                if pos>=0:
                    frame=self.buffer[:pos]
                    del self.buffer[:pos+1]
                    value=json.loads(frame)
                    if not isinstance(value,dict):
                        raise ValueError("invalid IPC reply")
                    return value
                if len(self.buffer)>=65536:
                    raise ValueError("oversized IPC reply")
                if not select.select([conn],[],[],min(POLL,left))[0]:
                    continue
                try:
                    data=conn.recv(65536-len(self.buffer))
                except BlockingIOError:
                    continue
                if not data:
                    raise ConnectionError("service closed IPC")
                self.buffer.extend(data)
        finally:
            conn.settimeout(original)

def command(args,deadline,*,input=None,**kw):
    """Keep waiting on the same child after a pause. Never run it twice."""
    if input is not None:
        # A timed-out communicate(input) can leave a partly written pipe.
        # Retrying communicate(None) will not finish that write. Provide a
        # complete anonymous file on the lab's private /tmp tmpfs instead.
        with tempfile.TemporaryFile(dir="/tmp") as payload:
            payload.write(input.encode("utf-8") if isinstance(input,str) else input)
            payload.seek(0)
            return command(args,deadline,stdin=payload,**kw)
    with subprocess.Popen(args,**kw) as proc:
        try:
            while True:
                left=deadline.left()
                if left<=0:
                    raise TimeoutError("active command deadline")
                try:
                    data,err=proc.communicate(timeout=min(left,POLL))
                except subprocess.TimeoutExpired:
                    continue
                if deadline.left()<=0:
                    raise TimeoutError("active command deadline")
                return subprocess.CompletedProcess(args,proc.returncode,data,err)
        finally:
            if proc.poll() is None:
                proc.kill()

def output(args,seconds,*,input=None,deadline=None,**kw):
    result=command(args,deadline or Budget("command",seconds),input=input,
                   stdout=subprocess.PIPE,text=True,**kw)
    if result.returncode:
        raise subprocess.CalledProcessError(result.returncode,args)
    return result.stdout.strip()

def resolved_snapshot(field):
    # resolvectl enumerates links and then reads them individually. A removed
    # tunnel can disappear between those calls. Discard the entire snapshot.
    # The caller still needs two complete snapshots from the new generation.
    if field not in ("dns","domain"):
        raise ValueError("unexpected resolved field")
    args=["resolvectl",field]
    reply=command(args,Budget("resolver-read",5,observer=LEDGER),
                  stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    if reply.returncode==0:
        return reply.stdout.strip()
    missing=re.fullmatch(
        r"Failed to get link data for ([1-9][0-9]*): Unknown object '/org/freedesktop/resolve1/link/_3\1'\.?",
        reply.stderr.strip())
    if reply.returncode==1 and missing:
        record("DIAG resolved link disappeared during",field)
        return None
    raise subprocess.CalledProcessError(reply.returncode,args)

def run_test(label,seconds,command,*,allowance=MAX_PAUSE,**kw):
    # Keep a hard limit in Go / GNU timeout as well as an active time limit.
    budget=Budget(label,seconds,allowance=allowance)
    with subprocess.Popen(command,**kw) as proc:
        try:
            while proc.poll() is None:
                left=budget.left()
                if left<=0:
                    raise TimeoutError("active test deadline "+label)
                time.sleep(min(POLL,left))
            return proc.returncode if proc.returncode>=0 else 128-proc.returncode
        finally:
            if proc.poll() is None:
                proc.kill()

def supervise(group,seconds):
    script=Path(__file__).resolve().with_name("isolated.sh")
    command=["unshare","--mount","--pid","--fork","--mount-proc","--net",
             "--propagation","private","--kill-child=KILL","/bin/bash",str(script),
             os.readlink("/proc/self/ns/net"),os.readlink("/proc/self/ns/mnt"),group]
    try:
        return run_test("group-"+group,seconds,command,allowance=GROUP_PAUSE)
    except TimeoutError:
        record("TIMEOUT",group,"active deadline")
        return 124

def desktop_tests():
    if os.geteuid()==0:
        raise SystemExit("desktop tests must run as an ordinary user")
    separate={"delay":"TestUbuntuDelay","switch":"TestUbuntuClient",
              "presets":"TestDesktopPresetAndRuleExchange"}
    skip="|".join(["TestUbuntuNativeQR","TestUbuntuPortal","TestUbuntuWindowSetup",*separate.values()])
    cases={"contracts":"-test.skip=^("+skip+")$"}
    cases.update({label:"-test.run=^"+name+"$" for label,name in separate.items()})
    failed=False
    for label,selector in cases.items():
        record("CLIENT",label,"begin")
        seconds=420
        cmd=["/run/qa/desktop-tests","-test.v","-test.count=1",f"-test.timeout={seconds+MAX_PAUSE+5}s",selector]
        try:
            rc=run_test(label,seconds,cmd)
        except TimeoutError:
            rc=124
        if rc:
            record("FAIL client",label,"exit",rc)
            failed=True
        else:
            record("CLIENT",label,"complete")
    return int(failed)

def steal_ms():
    try:
        # Aggregate time for all guest CPUs, not elapsed time on one CPU.
        with open("/proc/stat",encoding="ascii") as f:
            return int(f.readline().split()[8])*1000//os.sysconf("SC_CLK_TCK")
    except (OSError,ValueError,IndexError):
        return 0

def monitor(group):
    # This process runs outside the private PID, net and mount namespaces.
    # A short, sleeping heartbeat lets us distinguish VM-wide pauses from
    # a stalled child without burning a CPU or changing system timers.
    before=steal_ms()
    last=time.monotonic()
    start=last
    raw_clock=getattr(time,"CLOCK_MONOTONIC_RAW",time.CLOCK_MONOTONIC)
    raw=time.clock_gettime(raw_clock)
    maximum=0
    while True:
        ready,_,_=select.select([0],[],[],.1)
        now=time.monotonic()
        maximum=max(maximum,now-last-.1)
        last=now
        if not ready:
            continue
        chunk=os.read(0,65536)
        if not chunk:
            break
        sys.stdout.buffer.write(chunk)
        sys.stdout.buffer.flush()
    drift=round(((last-start)-(time.clock_gettime(raw_clock)-raw))*1000)
    print(f"\nOUTER {group} max_pause_ms={round(maximum*1000)} steal_ms={max(0,steal_ms()-before)} drift_ms={drift}")

def interrupted(group,log):
    # A retry cannot turn a leak, bad route, invalid credentials, a failed Go
    # test or a broken sandbox into a pass. Only retry an interrupted startup.
    if re.search(r"^(?:FAIL|--- (?:FAIL|SKIP)|AssertionError|PermissionError|panic:)",log,re.M):
        return False
    if re.findall(r"^GROUP (\w+ \w+) \d+$",log,re.M)!=[group+" PARTIAL"]:
        return False
    # A pause in a completed case must not excuse a later failure.
    markers=r"^(?:RUN |RESUME |RETRY |READY |PASS (?!GUI Connect created the TUN$)).*$"
    latest=re.split(markers,log,flags=re.M)[-1]
    gaps=re.findall(r"^DIAG "+group+r" scheduling gap seconds ([0-9]+(?:\.[0-9]+)?)$",latest,re.M)
    if not gaps or max(map(float,gaps))<5:
        return False
    # Independently corroborate the pause outside the lab. Delays in the
    # namespace alone (e.g. a blocked fixture) must not authorize a retry.
    outer=re.findall(r"^OUTER "+group+r" max_pause_ms=(\d+)\b",log,re.M)
    if not outer or int(outer[-1])<max(map(float,gaps))*1000-500:
        return False
    errors=re.findall(r"^(\w+Error: .*)$",log,re.M)
    if not errors:
        return False
    if errors==["RuntimeError: local multi-protocol relay running"]:
        return f"TIMEOUT {group} relay-start\n" in latest
    if errors==["RuntimeError: activated private service socket"]:
        return (f"TIMEOUT {group} service-socket\n" in latest and
                "PASS activated private service socket" not in log)
    if group=="desktop":
        if errors!=["RuntimeError: timeout actual VPN and direct paths",
                    "RuntimeError: independent desktop and notification flows"]:
            return False
        attempts=re.findall(r"^DIAG desktop desktop-connect (\{.*\})$",latest,re.M)
    else:
        failure=re.fullmatch(r"ConnectError: connect (off|blacklist|whitelist) VERIFY_FAILED",errors[0])
        if len(errors)!=1 or not failure:
            return False
        pattern=r"^DIAG "+group+r" connect "+failure[1]+r" ConnectError (\d+(?:\.\d+)?)s (\{.*\})$"
        attempts=[data for elapsed,data in re.findall(pattern,latest,re.M) if float(elapsed)>=10]
    if len(attempts)!=1:
        return False
    try:
        state=json.loads(attempts[0])
        return (state["guard"] is True and
                all(state[k] is True for k in ("rules_restored","dns_restored","domains_restored")) and
                all(state[k] is False for k in ("native","tun")) and state["busy_tables"]==[] and
                all(state[k] is None for k in ("daemon","relay","fixtures")) and
                state["dns_packets"] in ([0,0],[0,0,0,0]) and
                state["verification_stages"][-1] in EXPIRED)
    except (ValueError,IndexError,KeyError,TypeError):
        return False

if __name__=="__main__":
    if sys.argv[1:]==["desktop-tests"]:
        raise SystemExit(desktop_tests())
    if sys.argv[1:]==["desktop-setup"] and os.geteuid()!=0:
        cmd=["/run/qa/desktop-tests",f"-test.timeout={65+MAX_PAUSE+5}s",
             "-test.run","^(TestUbuntuPortal|TestUbuntuWindowSetup)$","-test.v"]
        raise SystemExit(run_test("desktop-setup",65,cmd))
    command,group=sys.argv[1],sys.argv[-1]
    if group not in ("desktop","client","protocols","resume","faults"):
        raise SystemExit(64)
    if command=="supervise" and len(sys.argv)==4:
        raise SystemExit(supervise(group,int(sys.argv[2])))
    if command=="observe":
        monitor(group)
    elif command=="interrupted":
        raise SystemExit(0 if interrupted(group,sys.stdin.read()) else 1)
    else:
        raise SystemExit(64)
