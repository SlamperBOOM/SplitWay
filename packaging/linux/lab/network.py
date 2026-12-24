import atexit, base64, zlib, secrets
import contextlib, grp, json, os, shutil, signal, socket, subprocess
import sys, tempfile, time, uuid
from pathlib import Path
from runpy import run_path

def run(*args, **kw):
    return timing["output"](args,20,**kw)

def check(ok, label):
    if not ok:
        raise RuntimeError(label)
    record("PASS",label)
    results.append(label)

def wait_for(predicate, seconds=12, *, startup=None):
    deadline=Budget(startup or "network-state",seconds,observer=timing["LEDGER"])
    extended=False
    while True:
        if predicate():
            return True
        previous=deadline.last
        remaining=deadline.left()
        # A guest may first schedule the parent after a pause. Allow a new
        # fixture one short interval to run, then require actual readiness.
        if startup and not extended and deadline.last-previous>=4 and remaining<4:
            record("RECHECK",phase,startup)
            deadline=Budget(startup,4,observer=timing["LEDGER"],allowance=deadline.reserve)
            remaining=4
            extended=True
        if not remaining:
            return False
        time.sleep(min(.15,remaining))

def tables():
    listing=json.loads(run("nft","-j","list","tables"))
    return [(v["table"]["family"],v["table"]["name"]) for v in listing["nftables"] if "table" in v]

def locked():
    return ("inet","splitway_guard") in tables()

def routes():
    return tuple(run("ip","-N",family,"rule","show") for family in ("-4","-6"))

gid=grp.getgrnam("splitway").gr_gid
uid=int(os.environ.get("TEST_UID","1000"))
if os.geteuid()!=0 or os.getppid()!=1 or not Path("/run/resolver.log").exists() or set(os.listdir("/sys/class/net"))!={"lo"}:
    raise SystemExit("use the isolated Ubuntu lab runner")
phase=sys.argv[1] if len(sys.argv)==2 else ""
if phase not in ("desktop","client","protocols","resume","faults"):
    raise SystemExit("use a named test group")
# Python -I deliberately excludes the current directory. Use the root-owned
# sibling from the verified bundle, never a module from the test account.
timing=run_path(str(Path(__file__).with_name("clock_guard.py")))
Budget,Replies,record=timing["Budget"],timing["Replies"],timing["record"]
results=[]
record("BEGIN",phase)

# Capture only fixed stage names. The original process output stays on an
# anonymous file in the namespace's private tmpfs, never in the report.
service_log=tempfile.TemporaryFile(dir="/run")
def verification_stages():
    end=os.fstat(service_log.fileno()).st_size
    data=os.pread(service_log.fileno(),min(end,8192),max(0,end-8192))
    allowed={"preflight","tun","stub-resolver","policy-rules","resolved-domains",
             "policy-read","policy-read-timeout","resolved-timeout","route-timeout",
             "recheck-timeout","startup-timeout","cancelled",
             "resolved-dns","resolved-pending","interrupted-dns","policy-restart",
             "route-probe","route-snapshot","route-cleanup","firewall","app-policy",
             "relay-dns","domain-policy"}
    stages=[line.rpartition("SplitWay verification stage=")[2]
            for line in data.decode("utf8","replace").splitlines()]
    return [s for s in stages if s in allowed][-5:]

def report_resamples():
    end=os.fstat(service_log.fileno()).st_size
    data=os.pread(service_log.fileno(),min(end,65536),max(0,end-65536))
    count=data.count(b"SplitWay rechecking network after delayed startup")
    if count:
        record("RESAMPLED",phase,count)
    restarted=data.count(b"SplitWay restarting policy after interrupted DNS publication")
    if restarted:
        record("RESTARTED",phase,restarted)

def partial_result():
    report_resamples()
    record("DIAG",phase,"verification stages",verification_stages())
    record("GROUP",phase,"PARTIAL",len(results))

atexit.register(partial_result)
ns="sw-test-"+uuid.uuid4().hex[:8]
dev="swtest0"
sock="/run/splitway.sock"
core="/usr/lib/splitway/sing-box"
initial_tables=tables()
initial_routes=routes()
if locked() or run("ip","netns","list") or run("ip","route","show","default"):
    raise SystemExit("Unexpected network state. Restore a fresh VM snapshot.")
key=str(uuid.uuid4())
link="vless://"+key+"@10.77.0.2:4567?security=tls&sni=relay.test"
def start_service():
    # The outer installer verifies the real systemd socket. Recreate that
    # socket's identity and ACL here, inside the throwaway private /run.
    Path(sock).unlink(missing_ok=True)
    p=subprocess.Popen(["setpriv","--no-new-privs","--bounding-set=-all,+net_admin,+net_raw,+sys_ptrace,+dac_read_search","--regid=splitway-engine","--clear-groups","systemd-socket-activate","-l",sock,"/usr/lib/splitway/splitwayd"],stderr=service_log)
    cleanup.callback(stop,p)
    ready=wait_for(lambda: Path(sock).is_socket() and p.poll() is None,startup="service-socket")
    if not ready and p.poll() is None:
        record("TIMEOUT",phase,"service-socket")
    check(ready,"activated private service socket")
    os.chown(sock,0,gid)
    os.chmod(sock,0o660)
    return p

# Connect as an ordinary desktop UID with optional supplementary membership.
def open_socket(member=True, owner=uid):
    s=socket.socket(socket.AF_UNIX)
    s.settimeout(15)
    groups=os.getgroups()
    try:
        os.setgroups([gid] if member else [])
        os.setegid(owner)
        os.seteuid(owner)
        s.connect(sock)
    except BaseException:
        s.close()
        raise
    finally:
        os.seteuid(0)
        os.setegid(0)
        os.setgroups(groups)
    return s

def send(s, payload):
    s.sendall(json.dumps(payload).encode()+b"\n")

def single(action, owner=uid, **fields):
    with open_socket(owner=owner) as s:
        # Even a rejected native connection can run through the entire setup.
        deadline=Budget("request-"+action,90 if action=="connect" else 15)
        send(s,dict(action=action,**fields))
        return Replies(s).read(deadline)

def network_state():
    # The lab has a private network namespace. Record only state, never
    # profiles, socket requests, command lines or guest DNS addresses.
    state={"guard":locked(),"tun":Path("/sys/class/net/Splitway-Rules").exists(),
           "native":Path("/sys/class/net/sw-vpn0").exists(),
           "rules_restored":routes()==initial_routes,
           "dns_restored":timing["resolved_snapshot"]("dns")==dns_before,
           "domains_restored":timing["resolved_snapshot"]("domain")==domains_before}
    busy=[]
    for family in ("-4","-6"):
        lines=run("ip","-N",family,"route","show","table","all").splitlines()
        for table in ("2022","2322"):
            if any(" table "+table+" " in " "+l+" " for l in lines):
                busy.append(family+"/"+table)
    state["busy_tables"]=busy
    return state

def diagnose(reason):
    try:
        state=network_state()
        state.update(daemon=service.poll(),relay=relay.poll(),fixtures=web.poll(),
                     dns_packets=leaks(),verification_stages=verification_stages())
        record("DIAG",phase,reason,json.dumps(state,sort_keys=True))
    except Exception as err:
        record("DIAG",phase,reason,"state unavailable",type(err).__name__)

def settled(state):
    return not (state["tun"] or state["native"] or state["busy_tables"]) and all(
        state[k] for k in ("rules_restored","dns_restored","domains_restored"))

def wait_restored(protected, label):
    # A reply from the daemon does not acknowledge asynchronous link removal
    # in systemd-resolved. Require two complete snapshots, including both TUNs.
    deadline=Budget("teardown",22)
    stable=0
    while deadline.left()>0:
        state=network_state()
        if state["guard"]!=protected:
            diagnose(label)
            raise RuntimeError(label+" unexpected firewall state")
        if settled(state):
            ping=single("ping")
            if ping.get("state")=="Ready" and bool(ping.get("blocked"))==protected:
                stable+=1
                if stable==2:
                    record("READY",phase,label,"guard="+str(protected))
                    return
            else:
                stable=0
        else:
            stable=0
        time.sleep(.35)
    diagnose(label)
    raise RuntimeError(label+" network cleanup timeout")

class ConnectError(RuntimeError):
    def __init__(self,mode,code):
        self.code=code
        super().__init__("connect "+mode+" "+str(code))

def resume_session(label,**kw):
    for attempt in (1,2):
        wait_restored(True,label)
        if any(leaks()):
            raise RuntimeError(label+" DNS leak before resume")
        record("RESUME",label,"attempt",attempt)
        try:
            return Session(resume=True,protect=True,**kw)
        except (ConnectError,TimeoutError) as err:
            if isinstance(err,ConnectError) and err.code!="VERIFY_FAILED":
                raise
            if attempt==2 or not locked():
                raise
            # Recheck the blocked path and ownership before a single retry.
            # Do not unlock, ignore errors, or retry authentication failures.
            record("RETRY",label,"VERIFY_FAILED" if isinstance(err,ConnectError) else "TIMEOUT")
            wait_restored(True,label+" retry")
            if probe(other,negative=True)!="blocked" or probe(other,v6,negative=True)!="blocked" or any(leaks()):
                raise RuntimeError(label+" leak after failed resume")
    raise AssertionError("unreachable")

class Session:
    def __init__(self, mode="off", rules=(), protect=True, raw=link, stats=False, lan=False, resume=False):
        self.s=open_socket()
        self.replies=Replies(self.s)
        started=time.monotonic()
        deadline=Budget("connect",90)
        try:
            send(self.s,dict(action="connect",mode=mode,link=raw,rules=rules,killSwitch=protect,stats=stats,lan=lan,resume=resume))
            self.delay=0
            # Initial setup can include native startup, route checks and
            # cleanup. Never renew the budget on an intermediate Delay.
            reply=self.replies.read(deadline)
            if reply.get("state")=="Delay":
                self.delay=reply.get("delayMs",0)
                reply=self.replies.read(deadline)
            if reply.get("state")!="Connected":
                raise ConnectError(mode,reply.get("code"))
            check(locked()==protect,mode+" verified, firewall="+str(protect))
        except BaseException as e:
            self.close()
            diagnose("connect "+mode+" "+type(e).__name__+" %.1fs"%(time.monotonic()-started))
            raise

    def sample(self):
        deadline=Budget("traffic",12)
        while True:
            r=self.replies.read(deadline)
            if r.get("state")=="Traffic" and r.get("bytesUp",0)>0 and r.get("bytesDown",0)>0:
                return True
            if r.get("state") in ("Failed","Disconnected"):
                return False

    def terminal(self):
        deadline=Budget("terminal",50)
        while True:
            r=self.replies.read(deadline)
            if r.get("state") in ("Failed","Disconnected","Applied"):
                return r

    def close(self):
        self.s.close()

    def disconnect(self):
        try:
            self.s.sendall(b"X")
            answer=self.terminal()
            state=answer.get("state")
            code=answer.get("code","")
            if code not in ("","LINUX_FIREWALL","LINUX_LOCKED","VERIFY_FAILED","ENGINE_START_FAILED","POLICY_RELOAD"):
                code="OTHER"
            released=state=="Disconnected" and not locked()
            if not released:
                diagnose("manual-stop "+state+" "+code)
            check(released,"manual disconnect releases protection")
        finally:
            self.close()

# Simulated Internet in a second network namespace. The source IP observed
# by HTTP distinguishes the direct path from a request made by the relay.
fixtures=r"""
import socketserver,threading,socket,struct,ssl,sys,re
from pathlib import Path
from http.server import BaseHTTPRequestHandler
def answer(q):
    i=12
    while q[i]: i+=q[i]+1
    typ=q[i+1:i+3]
    data=b'\x02ns\x03lab\x00' if typ==b'\x00\x02' else socket.inet_aton('192.0.2.10')
    if q[12:i].lower()==b'\x0cswitch-relay\x04test' and typ==b'\x00\x01':
        data=socket.inet_aton('10.77.0.2')
    success=typ in [b'\x00\x01',b'\x00\x02']
    if q[12:i].lower()==b'\x07missing\x04test':
        return q[:2]+struct.pack('!HHHHH',0x8183,1,0,0,0)+q[12:i+5]
    a=q[:2]+struct.pack('!HHHHH',0x8180,1,int(success),0,0)+q[12:i+5]
    if success: a+=b'\xc0\x0c'+typ+struct.pack('!HIH',1,5,len(data))+data
    return a
class Datagram(socketserver.BaseRequestHandler):
    def handle(self):
        data,server=self.request
        server.sendto(answer(data),self.client_address)
class DNS(socketserver.StreamRequestHandler):
    def handle(self):
        while True:
            try:
                self.connection.settimeout(8)
                size=self.rfile.read(2)
                if len(size)!=2: return
                length=int.from_bytes(size,'big')
                q=self.rfile.read(length)
                if len(q)!=length: return
                a=answer(q)
                self.wfile.write(len(a).to_bytes(2,'big')+a)
            except (BrokenPipeError,ConnectionResetError,TimeoutError):
                return
class HTTP(BaseHTTPRequestHandler):
    # Probes sometimes open only TCP, and switches deliberately break open
    # connections. Use the standard HTTP parser for empty or idle streams.
    protocol_version="HTTP/1.1"
    timeout=8
    def log_message(self,*args):
        pass
    def handle(self):
        try:
            super().handle()
        except (BrokenPipeError,ConnectionResetError):
            return
    def reply(self,status,body=b"",feed=False):
        self.close_connection=True
        self.send_response_only(status)
        self.send_header("Connection","close")
        if feed:
            self.send_header("Profile-Title","QA")
            self.send_header("Content-Type","text/plain")
        if status!=204:
            self.send_header("Content-Length",str(len(body)))
        self.end_headers()
        if body and self.command!="HEAD":
            self.wfile.write(body)
    def do_GET(self):
        # Record delivery before responding. An interrupted read by the
        # client must never turn a delivered request into a blocked one.
        match=re.fullmatch(r"/route/([0-9a-f]{32})",self.path)
        if match:
            with (Path(sys.argv[3])/match[1]).open("x") as receipt:
                receipt.write(self.client_address[0])
        self.reply(200,self.client_address[0].encode())
class Delay(HTTP):
    def do_GET(self):
        if self.path=="/qa":
            self.reply(200,b'vless://11111111-2222-4333-8444-555555555555@relay.test:4567?security=tls#QA\n',True)
        else:
            self.reply(204)
    do_HEAD=do_GET
class V6(socketserver.ThreadingTCPServer):
    address_family=socket.AF_INET6
    def server_bind(self):
        self.socket.setsockopt(socket.IPPROTO_IPV6,socket.IPV6_V6ONLY,1)
        super().server_bind()
socketserver.ThreadingTCPServer.allow_reuse_address=True
threads=[socketserver.ThreadingUDPServer(('1.1.1.1',53),Datagram),socketserver.ThreadingTCPServer(('1.1.1.1',53),DNS),socketserver.ThreadingTCPServer(('0.0.0.0',8080),HTTP),V6(('::',8080),HTTP)]
ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(sys.argv[1],sys.argv[2])
class TLS(socketserver.ThreadingTCPServer):
    # Handshake on the worker, not on accept(). A cancelled latency probe
    # must not stall every subsequent HTTPS request.
    daemon_threads=True
    def process_request_thread(self,request,address):
        try:
            request.settimeout(6)
            secured=ctx.wrap_socket(request,server_side=True)
        except OSError:
            request.close()
            return
        super().process_request_thread(secured,address)
delay=TLS(('192.0.2.10',443),Delay)
threads.append(delay)
for server in threads: threading.Thread(target=server.serve_forever,daemon=True).start()
print("READY",flush=True)
threading.Event().wait()
"""
client=r"""
import errno,ipaddress,socket,sys
ip,host,token,seconds=sys.argv[1:]
try:
    with socket.create_connection((ip,8080),timeout=float(seconds)) as s:
        s.sendall(('GET /route/'+token+' HTTP/1.1\r\nHost: '+host+'\r\nConnection: close\r\n\r\n').encode())
        with s.makefile('rb') as f:
            buf=f.read(4096)
        if not buf:
            print("closed")
        else:
            head,sep,body=buf.partition(b'\r\n\r\n')
            if not sep or not head.startswith(b'HTTP/1.1 200 '):
                raise ValueError("invalid route response")
            print(ipaddress.ip_address(body.decode("ascii")))
except TimeoutError:
    print("timeout")
except OSError as e:
    if e.errno not in (errno.EACCES,errno.EPERM,errno.ENETUNREACH,errno.EHOSTUNREACH,
                       errno.ECONNREFUSED,errno.ECONNRESET,errno.EPIPE,errno.ETIMEDOUT):
        raise
    print("rejected")
"""

def probe(app, ip="198.51.100.11", host="ordinary.example", *, negative=False):
    token=uuid.uuid4().hex
    receipt=receipts/token
    # Keep a short, bounded window for rejected attempts. Allow a direct
    # connection to settle across a network handover, without a second GET.
    got=run(str(app),"-S","-c",client,ip,host,token,"2" if negative else "6",
            user=uid,group=uid,extra_groups=[gid],env={"PYTHONHOME":"/usr","PATH":"/usr/bin:/bin"})
    if got not in ("timeout","closed","rejected"):
        if not receipt.is_file() or receipt.read_text()!=got:
            raise RuntimeError("route response has no matching server receipt")
        return got
    if not negative:
        return got
    # A missing reply alone does not demonstrate a block. Check the same
    # endpoint independently inside the simulated Internet, and reject
    # even late arrivals again at the end of the group.
    if receipt.exists():
        raise RuntimeError("blocked request reached the route server")
    control=uuid.uuid4().hex
    answer=run("ip","netns","exec",ns,sys.executable,"-I","-S","-c",client,ip,host,control,"6")
    if not (receipts/control).is_file() or (receipts/control).read_text()!=answer:
        raise RuntimeError("unavailable route server during negative check")
    blocked_receipts.append(receipt)
    if receipt.exists():
        raise RuntimeError("blocked request reached the route server")
    return "blocked"

def expect(app, expected, label, ip="198.51.100.11", host="ordinary.example"):
    try:
        got=probe(app,ip,host,negative=expected=="blocked")
        check(got==expected,label+" expected="+expected+" observed="+got)
    except Exception as err:
        diagnose("route "+label+" "+type(err).__name__)
        raise

def b64(data):
    return base64.b64encode(data).decode()

def peer_process(*cmd, **opts):
    p=subprocess.Popen(["ip","netns","exec",ns,*cmd],stderr=subprocess.DEVNULL,**opts)
    cleanup.callback(stop,p)
    return p

def peer_ready(server,transport,port):
    # Read only this test peer's network namespace. A startup check must
    # not depend on creating a new mount namespace for every poll of ss.
    proc=Path("/proc")/str(server.pid)
    if server.poll() is not None:
        return False
    try:
        if not (proc/"ns/net").samefile(Path("/run/netns")/ns):
            return False
        want=f"{port:04X}"
        state="0A" if transport=="tcp" else "07"
        for line in (proc/"net"/transport).read_text().splitlines()[1:]:
            fields=line.split()
            if len(fields)>3 and fields[1].endswith(":"+want) and fields[3]==state:
                return server.poll() is None
    except (FileNotFoundError,ProcessLookupError):
        pass
    return False

def wireguard(awg):
    name="sw-awg-peer" if awg else "sw-wg-peer"
    subnet="10.98.0" if awg else "10.99.0"
    port="51821" if awg else "51820"
    tool=str(Path(__file__).with_name("qa-wg"))
    sk=run(tool,"genkey")
    pk=run(tool,"pubkey",input=sk)
    ck=run(tool,"genkey")
    cp=run(tool,"pubkey",input=ck)
    psk=run(tool,"genpsk")
    extra=""
    if awg:
        hpk=run(tool,"genpsk")
        extra=f"Jc = 4\nJmin = 18\nJmax = 45\nS1 = 17\nS2 = 23\nS3 = 13\nS4 = 14\nH1 = 1021\nH2 = 1022\nH3 = 1023\nH4 = 1024\nHeaderProtectionKey = {hpk}\nRandomTrailers = on\n"
        def hexkey(encoded): return base64.b64decode(encoded).hex()
        payload=f"private_key={hexkey(sk)}\nlisten_port={port}\njc=4\njmin=18\njmax=45\ns1=17\ns2=23\ns3=13\ns4=14\nh1=1021\nh2=1022\nh3=1023\nh4=1024\nheader_protection_key={hexkey(hpk)}\nrandom_trailers=true\nreplace_peers=true\npublic_key={hexkey(cp)}\npreshared_key={hexkey(psk)}\nallowed_ip={subnet}.2/32\n"
        p=peer_process(str(test_peer),stdin=subprocess.PIPE,stdout=subprocess.PIPE,text=True)
        p.stdin.write(payload)
        p.stdin.close()
        check(p.stdout.readline().strip()=="READY","temporary AmneziaWG 3.1 peer")
    else:
        peer("link","add",name,"type","wireguard")
        with tempfile.NamedTemporaryFile(mode="w",dir=root,suffix=".conf") as cfg:
            cfg.write(f"[Interface]\nPrivateKey = {sk}\nListenPort = {port}\n"
                      f"[Peer]\nPublicKey = {cp}\nPresharedKey = {psk}\n"
                      f"AllowedIPs = {subnet}.2/32, 2001:db8:99::2/128\n")
            cfg.flush()
            run("ip","netns","exec",ns,tool,"setconf",name,cfg.name)
        peer("-6","addr","add","2001:db8:99::1/64","dev",name,"nodad")
    peer("addr","add",subnet+".1/24","dev",name)
    peer("link","set",name,"up")
    conf=f"[Interface]\nAddress = {subnet}.2/32\nDNS = 1.1.1.1\nPrivateKey = {ck}\n{extra}[Peer]\nPublicKey = {pk}\nPresharedKey = {psk}\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = 10.77.0.2:{port}\nPersistentKeepalive = 25\n"
    if not awg:
        conf=conf.replace("Address = "+subnet+".2/32","Address = "+subnet+".2/32, 2001:db8:99::2/128")
    return conf,subnet+".2"

def amnezia(conf):
    awg={"last_config":json.dumps({"config":conf.replace("1.1.1.1","$PRIMARY_DNS")})}
    blob=json.dumps({"description":"Local QA","dns1":"1.1.1.1","containers":[{"container":"amnezia-awg2","awg":awg}]}).encode()
    return "vpn://"+base64.urlsafe_b64encode(len(blob).to_bytes(4,"big")+zlib.compress(blob)).decode().rstrip("=")

def openvpn():
    def openssl(*args): return run("openssl",*args,stderr=subprocess.DEVNULL,cwd=root)
    opts=["-newkey","ec","-pkeyopt","ec_paramgen_curve:prime256v1","-nodes"]
    openssl("req","-x509",*opts,"-days","1","-subj","/CN=Lab CA","-addext","basicConstraints=critical,CA:TRUE","-keyout","ca.key","-out","ca.crt")
    for role in ("server","client"):
        openssl("req","-new",*opts,"-subj","/CN="+role,"-keyout",role+".key","-out",role+".csr")
        (root/"ext").write_text("basicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyAgreement\nextendedKeyUsage="+role+"Auth\n")
        openssl("x509","-req","-days","1","-in",role+".csr","-CA","ca.crt","-CAkey","ca.key","-CAcreateserial","-extfile","ext","-out",role+".crt")
    server=peer_process("/usr/lib/splitway/openvpn","--server","10.96.0.0","255.255.255.0","--topology","subnet","--dev","tun","--proto","udp4","--local","10.77.0.2","--port","1194","--push","dhcp-option DNS 1.1.1.1","--dh","none","--ca","ca.crt","--cert","server.crt","--key","server.key","--disable-dco","--verb","3",cwd=root,stdout=subprocess.DEVNULL)
    check(wait_for(lambda:peer_ready(server,"udp",1194),startup="openvpn-udp"),"local OpenVPN server with short-lived CA")
    return "client\ndev tun\nproto udp\nremote 10.77.0.2 1194\nremote-cert-tls server\nnobind\n" + "".join("<"+label+">\n"+(root/file).read_text()+"</"+label+">\n" for label,file in (("ca","ca.crt"),("cert","client.crt"),("key","client.key")))

def openvpn_login():
    # A second endpoint verifies inline credentials over TLS. Only the test
    # server is configured to compare its own generated file, never the client.
    user="user-"+secrets.token_hex(4)
    password=secrets.token_hex(14)
    expected=root/"expected"
    expected.write_text(user+"\n"+password+"\n")
    expected.chmod(0o600)
    run("/usr/lib/splitway/openvpn","--genkey","secret","protected.key",cwd=root)
    server=peer_process("/usr/lib/splitway/openvpn","--server","10.95.0.0","255.255.255.0",
                        "--topology","subnet","--dev","tun","--proto","tcp4-server","--local","10.77.0.2",
                        "--port","1195","--push","dhcp-option DNS 1.1.1.1","--dh","none",
                        "--ca","ca.crt","--cert","server.crt","--key","server.key","--disable-dco",
                        "--tls-crypt","protected.key","--verify-client-cert","none","--username-as-common-name",
                        "--script-security","2","--tmp-dir",str(root),"--auth-user-pass-verify",
                        "/usr/bin/cmp -s "+str(expected),"via-file","--verb","3",cwd=root,stdout=subprocess.DEVNULL)
    check(wait_for(lambda:peer_ready(server,"tcp",1195),startup="openvpn-tcp"),"local TCP OpenVPN endpoint with login verification")
    conf="client\ndev tun\nproto tcp-client\nremote 10.77.0.2 1195\nremote-cert-tls server\nnobind\n"
    for label,file in (("ca","ca.crt"),("tls-crypt","protected.key")):
        conf+="<"+label+">\n"+(root/file).read_text()+"</"+label+">\n"
    return conf+f"<auth-user-pass>\n{user}\n{password}\n</auth-user-pass>\n"

def test_protocol(name,raw,source,proxy=False):
    record("RUN",name)
    s=Session("blacklist",entries,raw=raw,stats=True,lan=True)
    check(s.delay>0,name+" connection latency")
    expect(other,source,name+" VPN path")
    expect(selected,direct,name+" per-application exception")
    expect(other,direct,name+" private LAN","10.77.0.2")
    check(socket.gethostbyname(uuid.uuid4().hex+".test.")=="192.0.2.10",name+" resolver through tunnel")
    check(leaks()==[0,0],name+" no physical DNS")
    if proxy:
        check(s.sample(),name+" nonzero VPN counters")
    s.disconnect()
    wait_restored(False,name+" teardown")
    check(leaks()==[0,0],name+" clean disconnect")

def desktop_suite(candidates):
    import pwd
    group=pwd.getpwuid(uid).pw_gid
    home=Path("/run/qa-home")
    runtime=Path("/run/qa-session")
    for d in (home,runtime):
        d.mkdir(mode=0o700)
    file=home/"samples.json"
    file.write_text(json.dumps(dict(candidates)))
    os.chown(file,uid,group)
    for d in (home,runtime):
        os.chown(d,uid,group)
    qa=Path("/run/qa")
    qa.mkdir()
    qa.chmod(0o755)
    for name in ("desktop-tests","platform-tests","daemon-tests","update-tests","bindings.json","session.sh","gui.py","desktop_bus.py","clock_guard.py"):
        shutil.copyfile(Path(__file__).with_name(name),qa/name)
        (qa/name).chmod(0o644 if name.endswith(".json") else 0o755)
    env={"HOME":str(home),"USER":pwd.getpwuid(uid).pw_name,"XDG_RUNTIME_DIR":str(runtime),"LANG":"C.UTF-8","PATH":"/usr/bin:/usr/sbin:/bin","GOMAXPROCS":"3","SHELL":"/bin/bash"}
    env["CHECK_AA"]=os.environ.get("CHECK_AA","0")
    env["SW_REPORT"]=os.environ.get("SW_REPORT",str(home))
    env["SPLITWAY_CHECK_CORE"]=core
    for test in (("platform-tests","daemon-tests","update-tests") if phase=="client" else ()):
        rc=timing["run_test"](test,100,[str(qa/test),"-test.timeout=705s","-test.v","-test.count=1"],
                              cwd=home,env=env,user=uid,group=group,extra_groups=[gid],stdin=subprocess.DEVNULL)
        check(rc==0,test+" unprivileged contracts")
    private_hosts=Path("/run/hosts")
    base_hosts=private_hosts.read_text()
    private_hosts.write_text(base_hosts+"10.77.0.2 backup-relay.test\n")
    desktop=subprocess.Popen(["dbus-run-session","--","bash",str(qa/"session.sh"),phase],cwd=home,env=env,user=uid,group=group,extra_groups=[gid],stdin=subprocess.DEVNULL)
    cleanup.callback(stop,desktop)
    dropped=False
    restored=False
    try:
        deadline=Budget("desktop-session",800,allowance=timing["GROUP_PAUSE"])
        while desktop.poll() is None and deadline.left()>0:
            if not dropped and (home/"interrupt").exists():
                private_hosts.write_text(base_hosts)
                observer("add table inet outage")
                observer("add chain inet outage input { type filter hook input priority -5; policy accept; }")
                observer("add rule inet outage input tcp dport 4567 drop")
                dropped=True
                record("RUN controlled primary server outage")
            if dropped and not restored and (home/"restore").exists():
                private_hosts.write_text(base_hosts+"10.77.0.2 backup-relay.test\n")
                observer("delete table inet outage")
                if not locked():
                    raise RuntimeError("firewall opened during primary restoration")
                (qa/"relay-restored").touch(mode=0o644)
                restored=True
            if dropped and not restored and not locked():
                raise RuntimeError("firewall opened during failover")
            time.sleep(.20)
        if phase=="desktop":
            if desktop.poll()!=0:
                diagnose("desktop-connect")
            check(desktop.poll()==0 and not (home/"bad-notification").exists(),"independent desktop and notification flows")
        else:
            check(desktop.poll()==0 and dropped and restored,"desktop flows and uninterrupted failover guard")
    finally:
        private_hosts.write_text(base_hosts)
        if dropped and not restored:
            discard("ip","netns","exec",ns,"nft","delete","table","inet","outage")
    check(not locked() and routes()==initial_routes,"desktop cleanup")

def native_protocols():
    wg,source=wireguard(False)
    candidates.append(("WireGuard",wg,source,False))
    awg,source=wireguard(True)
    candidates.append(("AmneziaWG 3.1",awg,source,False))
    candidates.append(("Amnezia vpn://",amnezia(awg),source,False))
    candidates.append(("OpenVPN",openvpn(),"10.96.0.2",False))
    candidates.append(("OpenVPN TCP tls-crypt",openvpn_login(),"10.95.0.2",False))

def proxies():
    tls=dict(enabled=True,certificate_path=str(cert),key_path=str(keyfile))
    tls_opts="security=tls&sni=relay.test"
    inbounds=[]
    candidates=[]
    remote="10.77.0.2"
    def add(proto,port,**settings):
        inbounds.append(dict(type=proto,tag="qa-"+str(port),listen=remote,listen_port=port,**settings))
    for port,name,transport,params in (
        (4567,"TCP",None,""),
        (4568,"WebSocket",dict(type="ws",path="/sw"),"&type=ws&path=%2Fsw"),
        (4569,"gRPC",dict(type="grpc",service_name="splitway"),"&type=grpc&serviceName=splitway"),
        (4570,"HTTP/2",dict(type="http",path="/h"),"&type=http&path=%2Fh&alpn=h2")):
        add("vless",port,users=[dict(uuid=key)],tls=tls,**({"transport":transport} if transport else {}))
        candidates.append(("VLESS TLS "+name,f"vless://{key}@{remote}:{port}?{tls_opts}{params}"))
    vmid=str(uuid.uuid4())
    add("vmess",4571,users=[dict(uuid=vmid)],tls=tls)
    vm=json.dumps(dict(v="2",ps="Local",add=remote,port="4571",id=vmid,aid="0",net="tcp",scy="auto",tls="tls",sni="relay.test")).encode()
    candidates.append(("VMess","vmess://"+b64(vm)))
    password=secrets.token_hex(18)
    add("trojan",4572,users=[dict(password=password)],tls=tls)
    candidates.append(("Trojan",f"trojan://{password}@{remote}:4572?{tls_opts}"))
    add("vmess",4577,users=[dict(uuid=vmid)],tls=tls,transport=dict(type="ws",path="/vm"))
    vmws=json.dumps(dict(v="2",ps="Local WS",add=remote,port="4577",id=vmid,aid="0",net="ws",path="/vm",scy="auto",tls="tls",sni="relay.test")).encode()
    candidates.append(("VMess WebSocket","vmess://"+b64(vmws)))
    add("trojan",4578,users=[dict(password=password)],tls=tls,transport=dict(type="ws",path="/tj"))
    candidates.append(("Trojan WebSocket",f"trojan://{password}@{remote}:4578?{tls_opts}&type=ws&path=%2Ftj"))
    for port,method,k in ((4573,"aes-256-gcm",password),(4574,"2022-blake3-aes-256-gcm",b64(os.urandom(32))),
                          (4580,"aes-128-gcm",password),(4581,"aes-192-gcm",password),
                          (4582,"chacha20-ietf-poly1305",password),(4583,"xchacha20-ietf-poly1305",password),
                          (4584,"2022-blake3-aes-128-gcm",b64(os.urandom(16))),(4585,"2022-blake3-chacha20-poly1305",b64(os.urandom(32)))):
        add("shadowsocks",port,method=method,password=k)
        login=base64.urlsafe_b64encode((method+":"+k).encode()).decode().rstrip("=")
        candidates.append(("Shadowsocks "+method,"ss://"+login+"@"+remote+":"+str(port)))
    obfs=secrets.token_hex(12)
    add("hysteria2",4575,users=[dict(password=password)],tls=tls,obfs=dict(type="salamander",password=obfs))
    candidates.append(("Hysteria2 QUIC",f"hysteria2://{password}@{remote}:4575?sni=relay.test&obfs=salamander&obfs-password={obfs}"))
    add("hysteria2",4579,users=[dict(password=password)],tls=tls)
    candidates.append(("Hysteria2 hy2://",f"hy2://{password}@{remote}:4579?sni=relay.test"))
    keys=run(core,"generate","reality-keypair").splitlines()
    private,public=(s.split(":")[-1].strip() for s in keys)
    side=secrets.token_hex(8)
    origin=peer_process("openssl","s_server","-accept","127.0.0.1:9443","-cert",cert,"-key",keyfile,"-tls1_3","-alpn","h2","-www",stdout=subprocess.DEVNULL,stdin=subprocess.DEVNULL)
    reality=dict(enabled=True,handshake=dict(server="127.0.0.1",server_port=9443),private_key=private,short_id=[side])
    add("vless",4576,users=[dict(uuid=key,flow="xtls-rprx-vision")],tls=dict(enabled=True,server_name="relay.test",reality=reality))
    candidates.append(("VLESS Reality Vision",f"vless://{key}@{remote}:4576?security=reality&sni=relay.test&pbk={public}&sid={side}&fp=chrome&flow=xtls-rprx-vision"))
    config.write_text(json.dumps({"log":{"disabled":True},"inbounds":inbounds,"outbounds":[{"type":"direct","tag":"direct"}]}))
    check(origin.poll() is None,"local Reality TLS endpoint")
    return candidates

def start_relay():
    server=peer_process(core,"run","-c",str(config),stdout=subprocess.DEVNULL)
    ready=wait_for(lambda:peer_ready(server,"tcp",4567),startup="relay-start")
    if not ready and server.poll() is None:
        record("TIMEOUT",phase,"relay-start")
    check(ready,"local multi-protocol relay running")
    return server

def stop(p):
    if p.poll() is None:
        p.terminate()
        try: p.wait(timeout=4)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()

def signal_engine(sig):
    # Signal only the engine of the isolated service, never a process by name.
    pid=str(service.pid)
    children=[]
    for d in Path("/proc").iterdir():
        if not d.name.isdigit():
            continue
        try:
            if os.readlink(d/"exe")==core and ("PPid:\t"+pid+"\n") in (d/"status").read_text():
                children.append(d)
        except (FileNotFoundError, ProcessLookupError, PermissionError):
            continue
    check(len(children)==1,"located the verified VPN engine")
    fd=os.pidfd_open(int(children[0].name))
    try:
        if os.readlink(children[0]/"exe")!=core or ("PPid:\t"+pid+"\n") not in (children[0]/"status").read_text():
            raise RuntimeError("engine identity changed")
        signal.pidfd_send_signal(fd,sig)
    finally:
        os.close(fd)

def discard(*args):
    subprocess.run(args,stderr=subprocess.DEVNULL,stdout=subprocess.DEVNULL,timeout=10)

def recover():
    stop(service)
    if locked():
        discard("nft","delete","table","inet","splitway_guard")

def interrupted(*args):
    raise KeyboardInterrupt
signal.signal(signal.SIGTERM,interrupted)
signal.signal(signal.SIGHUP,interrupted)
with contextlib.ExitStack() as cleanup:
    root=Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="swlab-",dir="/run")))
    test_peer=root/"test-peer"
    shutil.copyfile(Path(__file__).with_name("test-peer"),test_peer)
    test_peer.chmod(0o700)
    keyfile=root/"relay.key"
    cert=root/"relay.crt"
    run("openssl","req","-x509","-newkey","ec","-pkeyopt","ec_paramgen_curve:prime256v1","-nodes","-days","1","-subj","/CN=relay.test","-addext","subjectAltName=DNS:relay.test,DNS:www.gstatic.com,DNS:feed.test","-keyout",keyfile,"-out",cert,stderr=subprocess.DEVNULL)
    anchor=Path("/etc/ssl/certs")/(ns+".pem")
    with anchor.open("xb") as f:
        cleanup.callback(anchor.unlink,missing_ok=True)
        f.write(cert.read_bytes())
    # Only the public CA certificate is needed by non-root WebView tests.
    anchor.chmod(0o644)
    config=root/"relay.json"

    if not Path("/opt").exists():
        Path("/opt").mkdir()
        Path("/opt").chmod(0o755)
        cleanup.callback(Path("/opt").rmdir)
    apps=Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="swlab-",dir="/opt")))
    apps.chmod(0o755)
    selected,other=apps/"A"/"client",apps/"B"/"client"
    for binary in (selected,other):
        binary.parent.mkdir()
        binary.parent.chmod(0o755)
        shutil.copyfile(sys.executable,binary)
        binary.chmod(0o755)

    run("ip","netns","add",ns)
    cleanup.callback(discard,"ip","netns","del",ns)
    run("ip","link","add",dev,"type","veth","peer","name","swpeer0")
    cleanup.callback(discard,"ip","link","del",dev)
    run("ip","link","set","swpeer0","netns",ns)
    def peer(*args): return run("ip","-n",ns,*args)
    peer("link","set","lo","up")
    peer("link","set","swpeer0","up")
    peer("addr","add","10.77.0.2/24","dev","swpeer0")
    for addr in ("1.1.1.1","198.51.100.11","203.0.113.12","192.0.2.10"):
        peer("addr","add",addr+"/32","dev","lo")
    run("ip","addr","add","10.77.0.1/24","dev",dev)
    run("ip","link","set",dev,"up")
    run("ip","route","add","default","via","10.77.0.2")
    v6="2001:db8:41::1"
    peer("-6","addr","add","2001:db8:40::2/64","dev","swpeer0","nodad")
    peer("-6","addr","add",v6+"/128","dev","lo","nodad")
    run("ip","-6","addr","add","2001:db8:40::1/64","dev",dev,"nodad")
    run("ip","-6","route","add","default","via","2001:db8:40::2")
    run("resolvectl","dns",dev,"10.77.0.4")
    dns_before=run("resolvectl","dns")
    domains_before=run("resolvectl","domain")
    # Count direct DNS packets on the physical side, independently of the client.
    def observer(*args):
        return run("ip","netns","exec",ns,"nft",*args)
    observer("add table inet sw_observe")
    observer("add chain inet sw_observe input { type filter hook input priority 0; policy accept; }")
    for protocol in ("udp","tcp"):
        observer('add rule inet sw_observe input iifname "swpeer0" '+protocol+' dport 53 counter')
    def leaks():
        values=json.loads(observer("-j","list","table","inet","sw_observe"))
        return [e['counter']['packets'] for item in values['nftables'] for e in item.get('rule',{}).get('expr',[]) if "counter" in e]
    receipts=root/"receipts"
    receipts.mkdir(mode=0o700)
    blocked_receipts=[]
    web=subprocess.Popen(["ip","netns","exec",ns,"python3","-I","-u","-c",fixtures,str(cert),str(keyfile),str(receipts)],stdout=subprocess.PIPE,text=True)
    cleanup.callback(stop,web)
    check(web.stdout.readline().strip()=="READY","local DNS and HTTP fixtures")
    candidates=[(name,raw,"198.51.100.11",True) for name,raw in proxies()]
    relay=start_relay()
    service=start_service()
    cleanup.callback(recover)
    direct="10.77.0.1"
    via="198.51.100.11"
    entries=[{"kind":"app","value":str(selected)},{"kind":"domain","value":"listed.example"},{"kind":"cidr","value":"203.0.113.0/24"}]
    if phase in ("client","protocols"):
        native_protocols()
    elif phase in ("desktop","resume"):
        wg,source=wireguard(False)
        candidates.append(("WireGuard",wg,source,False))
    if phase in ("desktop","client"):
        desktop_suite([(name,raw) for name,raw,_,_ in candidates])
    elif phase=="protocols":
        record("TRANSPORTS",len(candidates))
        for case in candidates:
            test_protocol(*case)
        # Verify an incorrect password cannot produce a connected state, leak the
        # reason returned by the server, or silently remove network protection.
        login=next(text for name,text,_,_ in candidates if name=="OpenVPN TCP tls-crypt")
        wrong=login.split("<auth-user-pass>")[0]+"<auth-user-pass>\nlab\ninvalid\n</auth-user-pass>\n"
        rejected=single("connect",link=wrong,mode="off",killSwitch=True)
        check(rejected=={"state":"Failed","code":"AUTH_FAILED"} and locked(),"invalid OpenVPN credentials rejected privately")
        expect(other,"blocked","protection survives rejected OpenVPN credentials")
        check(single("unlock")=={"state":"Ready"},"unlock after OpenVPN rejection")
        for mode in ("off","blacklist","whitelist"):
            s=Session(mode,entries if mode!="off" else [])
            check(single("unlock").get("code")=="LINUX_IN_USE","active session protected")
            check(single("connect",mode="off",link=link).get("code")=="LINUX_IN_USE","second connection refused")
            listed=mode!="blacklist"
            expect(selected,via if listed else direct,"selected app")
            expect(other,direct if mode=="whitelist" else via,"same filename, different directory")
            expect(other,"192.0.2.10" if listed else direct,"domain rule","192.0.2.10","listed.example")
            expect(other,"203.0.113.12" if listed else direct,"CIDR rule","203.0.113.12")
            expect(other,"blocked","IPv6 inside session",v6)
            if mode=="off":
                expect(other,"blocked","local devices inaccessible with kill switch","10.77.0.2")
            check(socket.gethostbyname(mode+".test.")=="192.0.2.10","system DNS through relay")
            check(leaks()==[0,0],"no physical DNS packets")
            s.disconnect()
            wait_restored(False,mode+" teardown")
            check(leaks()==[0,0],"network restored")

    elif phase=="resume":
        expect(selected,direct,"ordinary access before VPN")
        expect(other,"2001:db8:40::1","IPv6 baseline",v6)
        expect(other,direct,"LAN baseline","10.77.0.2")
        try: open_socket(False).close()
        except PermissionError: check(True,"non-member rejected")
        else: raise RuntimeError("socket accepts non-members")
        check(single("ping")=={"state":"Ready"},"socket activation")
        check(single("ping",command="ignored").get("code")=="BAD_REQUEST","unknown command rejected")
        check(single("connect",link="invalid",mode="off").get("code")=="PROFILE_INVALID","invalid link rejected")
        check(single("connect",link=link,mode="whitelist",rules=[{"kind":"app","value":"/opt/nonexistent-swlab"}]).get("code")=="LINUX_APP","missing app rejected before connect")
        check(single("connect",link=link,mode="blacklist",rules=[entries[1],entries[1]]).get("code")=="RULE_INVALID","duplicate rules refused")
        check(single("connect",link=link,mode="blacklist",rules=[{"kind":"ip","value":"1.1.1.1"}]).get("code")=="RULE_INVALID","bypassed DNS refused")
        s=Session("blacklist",entries,stats=True,lan=True)
        expect(selected,direct,"original app rule")
        old_interface=socket.if_nametoindex("Splitway-Rules")
        send(s.s,dict(action="apply",mode="blacklist",rules=[dict(kind="app",value=str(other)),*entries[1:]]))
        check(s.terminal().get("state")=="Applied","policy modified while connected")
        check(wait_for(lambda: probe(selected)==via and probe(other)==direct),"running flows use new policy on next connection")
        check(socket.if_nametoindex("Splitway-Rules")==old_interface and locked(),"same TUN and active protection after edit")
        s.close()
        check(wait_for(lambda: single("ping").get("blocked")),"protected client closed")
        expect(other,"blocked","LAN closes after interrupted connection","10.77.0.2")
        check(single("connect",owner=uid+1,mode="off",link=link,resume=True,killSwitch=True).get("state")=="Failed","different user cannot reuse lock")
        s=resume_session("VLESS",lan=True,stats=True)
        expect(other,via,"reconnected with firewall continuously armed")
        s.disconnect()
        # A real dual-stack kernel peer, then loss of both service and engine.
        # No normal cleanup runs inside either process.
        dual=next(text for name,text,_,_ in candidates if name=="WireGuard")
        s=Session("whitelist",[dict(kind="cidr",value="2001:db8:41::/64")],raw=dual,lan=True)
        expect(other,"2001:db8:99::2","IPv6 whitelist through WireGuard",v6)
        expect(other,direct,"dual-stack whitelist leaves unlisted IPv4 direct")
        check(os.readlink("/proc/"+str(service.pid)+"/exe")=="/usr/lib/splitway/splitwayd","identified private daemon before crash")
        children=[]
        for d in Path("/proc").iterdir():
            if not d.name.isdigit():continue
            try:
                if os.readlink(d/"exe")==core and ("PPid:\t"+str(service.pid)+"\n") in (d/"status").read_text():
                    children.append(d)
            except (FileNotFoundError, ProcessLookupError, PermissionError):
                continue
        check(len(children)==1,"identified child for simultaneous crash")
        fd=os.pidfd_open(int(children[0].name))
        try:
            signal.pidfd_send_signal(fd,signal.SIGSTOP)
            service.kill()
            service.wait(timeout=4)
            signal.pidfd_send_signal(fd,signal.SIGKILL)
        finally:
            os.close(fd)
        s.close()
        check(locked() and wait_for(lambda:not Path("/sys/class/net/Splitway-Rules").exists()),"hard daemon crash kept protection")
        expect(other,"blocked","no internet after hard service crash")
        service=start_service()
        check(single("ping").get("blocked") and wait_for(lambda:routes()==initial_routes),"service restart reclaimed only its detached routing rules")
        expect(other,"blocked","strict LAN restored on daemon restart","10.77.0.2")
        check(single("unlock",owner=uid+1).get("code")=="LINUX_LOCKED","lock owner preserved across daemon crash")
        s=resume_session("WireGuard",raw=dual,lan=True)
        expect(other,"2001:db8:99::2","dual-stack exit after orphan recovery",v6)
        s.disconnect()
        # Resolve exact names to addresses, match with unrelated HTTP Host,
        # then remove the rule while keeping a whitelist session live.
        s=Session("whitelist",[dict(kind="domain",value="listed.example")],lan=True)
        identity=socket.if_nametoindex("Splitway-Rules")
        check(wait_for(lambda:probe(other,"192.0.2.10","different.test")=="192.0.2.10"),"whitelist uses resolved IP even without matching SNI")
        send(s.s,dict(action="apply",mode="whitelist",rules=[dict(kind="ip",value="198.51.100.11")]))
        check(s.terminal().get("state")=="Applied","whitelist accepts live IP edit")
        check(wait_for(lambda:probe(other,"192.0.2.10","different.test")==direct and probe(other)==via),"old resolved address removed and replacement applied")
        send(s.s,dict(action="apply",mode="whitelist",rules=[dict(kind="app",value=str(selected))]))
        check(s.terminal().get("state")=="Applied","first application added to live whitelist")
        check(wait_for(lambda:probe(other)==direct and probe(selected)==via),"live app edit changes only selected program")
        check(identity==socket.if_nametoindex("Splitway-Rules") and locked(),"whitelist edits preserve TUN identity and guard")
        s.disconnect()
    elif phase=="faults":
        s=Session(protect=False)
        s.close()
        wait_restored(False,"unprotected client exit")
        check(not locked(),"unprotected client exit")
        expect(other,direct,"unprotected fallback")
        s=Session(protect=False)
        stop(relay)
        check(s.terminal().get("code")=="VERIFY_FAILED" and not locked(),"relay loss with protection off")
        s.close()
        expect(other,direct,"direct fallback with protection off")
        relay=start_relay()

        s=Session("whitelist",entries)
        s.close()
        check(wait_for(lambda: single("ping").get("blocked")),"protected client exit leaves firewall")
        expect(selected,"blocked","no traffic after client crash")
        stop(service)
        service=start_service()
        check(single("ping").get("blocked"),"restart recovered the owner's lock")
        check(single("connect",link=link,mode="off",killSwitch=False).get("code")=="LINUX_LOCKED","unprotected request cannot override lock")
        check(single("unlock")=={"state":"Ready"},"unlock after restart")

        s=Session("blacklist",entries)
        selected.rename(selected.with_name("disabled"))
        check(s.terminal().get("code")=="VERIFY_FAILED" and locked(),"removal of selected executable invalidates policy")
        s.close()
        selected.with_name("disabled").rename(selected)
        check(single("unlock")=={"state":"Ready"},"unlock after invalidated policy")

        s=Session()
        stop(relay)
        check(s.terminal().get("code")=="VERIFY_FAILED","relay failure reported")
        s.close()
        check(single("ping").get("blocked") and locked(),"persistent lock after failure")
        expect(selected,"blocked","no IPv4 fallback")
        expect(other,"blocked","no IPv6 fallback",v6)
        check(single("unlock",owner=uid+1).get("code")=="LINUX_LOCKED","other UID cannot unlock")
        check(single("unlock")=={"state":"Ready"} and not locked(),"owner explicitly released")
        check(leaks()==[0,0],"no physical DNS after failure")
        expect(other,direct,"access returns after unlock")

        relay=start_relay()
        s=Session("whitelist",entries)
        signal_engine(signal.SIGKILL)
        check(s.terminal().get("state")=="Failed" and locked(),"hard engine crash leaves filter armed")
        s.close()
        expect(other,"blocked","direct exception closed after crash")
        check(single("unlock")=={"state":"Ready"} and not locked(),"unlock after engine crash")
        expect(other,direct,"physical network after engine crash")
        wait_restored(False,"post-crash")
        check(not any(leaks()),"post-crash routes and DNS")
        # Model a second network manager inside the lab. Stop our own
        # policy engine so that the daemon must handle detached rules.
        s=Session()
        foreign=(("-4","192.0.2.199"),("-6","2001:db8:de::1"))
        def alternate_rules(action):
            for family,source in foreign:
                run("ip",family,"rule",action,"priority","9009","from",source,"lookup","4242")
        alternate_rules("add")
        signal_engine(signal.SIGSTOP)
        try:
            s.s.sendall(b"X")
            reply=s.terminal()
        finally:
            s.close()
        check(reply=={"state":"Failed","code":"VERIFY_FAILED"} and locked(),"route conflict prevented unsafe disconnect")
        conflicting=routes()
        check(all(source in listing and "lookup 4242" in listing and
                  "iif Splitway-Rules [detached] goto 9010" in listing
                  for (_,source),listing in zip(foreign,conflicting)),"foreign and detached rules intact for both families")
        expect(other,"blocked","no traffic during route conflict")
        stop(service)
        service=start_service()
        check(single("ping").get("blocked") and routes()==conflicting,"restart preserved conflicting rules and protection")
        check(single("unlock",owner=uid+1).get("code")=="LINUX_LOCKED","conflict cannot transfer lock ownership")
        alternate_rules("del")
        stop(service)
        service=start_service()
        check(single("ping").get("blocked") and routes()==initial_routes,"only verified detached rules reclaimed after conflict")
        wait_restored(True,"route conflict recovery")
        check(not any(leaks()) and single("unlock")=={"state":"Ready"} and not locked(),"owner released guard after verified recovery")
        s=Session("blacklist",entries)
        expect(selected,direct,"reconnected after crash, app rule restored")
        expect(other,via,"reconnected after crash, default VPN restored")
        # Change both the physical gateway and DNS, and then switch back.
        dev2="swtest1"
        run("ip","link","add",dev2,"type","veth","peer","name","swpeer1")
        cleanup.callback(discard,"ip","link","del",dev2)
        run("ip","link","set","swpeer1","netns",ns)
        peer("link","set","swpeer1","up")
        peer("addr","add","10.78.0.2/24","dev","swpeer1")
        peer("-6","addr","add","2001:db8:50::2/64","dev","swpeer1","nodad")
        for protocol in ("udp","tcp"):
            observer('add rule inet sw_observe input iifname "swpeer1" '+protocol+' dport 53 counter')
        def switch(old,new,subnet,v6net):
            run("ip","link","set",new,"up")
            run("ip","addr","replace",subnet+".1/24","dev",new)
            run("ip","-6","addr","replace",v6net+"::1/64","dev",new,"nodad")
            run("ip","route","replace","default","via",subnet+".2","dev",new)
            run("ip","-6","route","replace","default","via",v6net+"::2","dev",new)
            run("ip","link","set",old,"down")
            run("resolvectl","dns",new,subnet+".4")
            # Wait across a full 10-second verification interval.
            time.sleep(11)
            check(locked() and Path("/sys/class/net/Splitway-Rules").exists(),"protected tunnel after network switch")
            check(socket.gethostbyname(new+".test.")=="192.0.2.10","DNS after switch")
            expect(other,"blocked","IPv6 after switch",v6)
        switch(dev,dev2,"10.78.0","2001:db8:50")
        expect(selected,"10.78.0.1","selected app on second network")
        expect(other,via,"default tunnel on second network")
        s.disconnect()
        s=Session("whitelist",entries)
        switch(dev2,dev,"10.77.0","2001:db8:40")
        expect(selected,via,"selected app tunnel after switch back")
        expect(other,direct,"other app direct after switch back")
        run("resolvectl","domain",dev,"~conflict.test")
        check(s.terminal().get("code")=="VERIFY_FAILED" and locked(),"conflicting DNS route triggers protection")
        s.close()
        run("resolvectl","domain",dev,"")
        check(single("unlock")=={"state":"Ready"},"unlock after DNS conflict")
        check(leaks()==[0,0,0,0],"no physical DNS on either network")
        # Positive control for the packet counter. This datagram stays in the VM.
        with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as control:
            control.sendto(b"offline-test",("10.77.0.2",53))
        check(wait_for(lambda: sum(leaks())>0,2),"observer detected a direct DNS-port packet after unlock")
    check(not locked() and routes()==initial_routes,"no guard or routing rules left before cleanup "+phase)
    if blocked_receipts:
        if web.poll() is not None:
            raise RuntimeError("route observer exited before the final check")
        stop(web)
        if any(path.exists() for path in blocked_receipts):
            raise RuntimeError("late delivery of a blocked request")
        record("RECEIPTS",phase,"confirmed blocks",len(blocked_receipts))
check(tables()==initial_tables and routes()==initial_routes and not Path("/sys/class/net/"+dev).exists(),"cleanup")
atexit.unregister(partial_result)
report_resamples()
record("GROUP",phase,"PASS",len(results))
