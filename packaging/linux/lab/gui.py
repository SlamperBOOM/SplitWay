"""Black-box checks on the installed unprivileged WebKitGTK application."""
import contextlib
import dbus
import io
import json
import os
import re
import socket
import struct
import subprocess
import tempfile
import time
from pathlib import Path
from runpy import run_path
from gi.repository import Gio
from PIL import Image,ImageChops

tunnel=Path("/sys/class/net/Splitway-Rules")
timing=run_path(str(Path(__file__).with_name("clock_guard.py")))

def timer(label,seconds):
    return timing["Budget"]("gui-"+label,seconds,clock=time,observer=timing["LEDGER"])

def child_exit(proc,seconds):
    deadline=timer("exit",seconds)
    while True:
        left=deadline.left()
        if not left:
            raise TimeoutError("active desktop process exit deadline")
        status=proc.poll()
        if status is not None:
            return status
        time.sleep(min(.15,left))

def x(*args):
    return timing["output"](["xdotool",*map(str,args)],10,deadline=timer("input",10),stderr=subprocess.DEVNULL)

def screen():
    b=(frames/"Xvfb_screen0").read_bytes()
    h=struct.unpack_from(">25I",b)
    offset=h[0]+h[19]*12
    if h[1]!=7 or h[11]!=32 or h[4:6]!=(960,720):raise RuntimeError("unexpected Xvfb pixel layout")
    return Image.frombytes("RGB",(h[4],h[5]),b[offset:],"raw","BGRX",h[12],1)

def capture(name,tab=None):
    im=screen()
    if tab is not None:
        strip=tab_strip(im)
        if strip is None or strip[1]!=tab:
            raise RuntimeError("unexpected tab while capturing "+name)
    im.save(screens/(name+".png"))
    return im

def run_check(ok,label):
    if not ok: raise RuntimeError(label)
    os.write(1,("PASS GUI "+label+"\n").encode())

def wait(label,fn,seconds=36,operation="wait"):
    deadline=timer(operation,seconds)
    while deadline.left():
        if app.poll() is not None: raise RuntimeError("desktop process exited")
        value=fn()
        left=deadline.left()
        if not left:
            break
        if value:
            run_check(True,label)
            return value
        time.sleep(min(.4,left))
    raise RuntimeError("timeout "+label)

def click(px,py):
    x("mousemove","--sync",px,py,"click","1","mousemove",959,719)

def source(ip):
    try:
        with socket.create_connection((ip,8080),timeout=2) as c:
            c.sendall(b"GET / HTTP/1.1\r\nHost: gui.test\r\nConnection: close\r\n\r\n")
            return c.makefile("rb").read().split(b"\r\n\r\n")[-1].decode()
    except OSError:return ""

def visible():
    try:return bool(x("search","--onlyvisible","--name","[Ss]plit[Ww]ay"))
    except subprocess.CalledProcessError:return False

desktop_id="com.splitway.SplitWay"

def check_launcher(win):
    entry=Gio.DesktopAppInfo.new(desktop_id+".desktop")
    run_check(entry is not None and entry.get_display_name()=="SplitWay" and
              entry.get_executable()=="/usr/bin/splitway" and entry.get_startup_wm_class()==desktop_id and
              desktop_id in entry.get_icon().get_names(),"GNOME resolves SplitWay launcher and icon")
    with Image.open("/usr/share/icons/hicolor/64x64/apps/"+desktop_id+".png") as im:
        run_check(im.size==(64,64) and im.convert("RGBA").getbbox() is not None,"installed PNG icon")
    # Wails uses G_APPLICATION_NON_UNIQUE and handles second launches itself.
    # A well-known D-Bus service is optional. Verify the actual mapped window
    # and the shell's association with the installed desktop file.
    data=timing["output"](["xprop","-id",win,"WM_CLASS","_GTK_APPLICATION_ID","_NET_WM_PID"],5,
                          deadline=timer("properties",5))
    window_class,gtk_id,pid=data.splitlines()
    print("IDENTITY X11",window_class[:150],gtk_id[:120],flush=True)
    run_check(window_class.endswith('"'+desktop_id+'", "'+entry.get_startup_wm_class()+'"') and
              x("getwindowname",win)=="SplitWay","X11 class and title")
    run_check(pid.endswith(" = "+str(app.pid)) and
              gtk_id.endswith(' = "'+desktop_id+'"'),"X11 launcher matches running process")

def changed(previous,current=None):
    diff=ImageChops.difference(screen() if current is None else current,previous).convert("L")
    return sum(diff.histogram()[30:])>4100

def tab_strip(frame):
    # On the fixed 960 x 720 display the top bar contains the brand followed
    # by four labels. Their widths vary with locale, font and selected weight.
    # Read the text spans and require exactly one yellow underline.
    pixels=frame.load()
    spans=[]
    for pos in range(10,640):
        if not any(min(pixels[pos,y])>=90 for y in range(14,35)):
            continue
        if not spans or pos-spans[-1][1]>12:
            if len(spans)==5:
                break
            spans.append([pos,pos])
        else:
            spans[-1][1]=pos
    if len(spans)!=5 or not 19<=spans[0][0]<=32 or any(not 20<=b-a<=130 for a,b in spans):
        return None
    centers=[(a+b)//2 for a,b in spans[1:]]
    def yellow(rgb):
        r,g,b=rgb
        return r>195 and g>130 and b<100
    active=[i for i,xpos in enumerate(centers)
            if all(yellow(pixels[xpos+dx,46]) for dx in (-9,0,9))]
    return (centers,active[0]) if len(active)==1 else None

def open_tab(index,name,*,arrow=False):
    # Never repeat a relative key or click the previous page after sending
    # the key. If the event was queued, both inputs must lead to the same tab.
    original=None
    previous=None
    retry=None
    stable=None
    via_key=False
    def ready():
        nonlocal original,previous,retry,stable,via_key
        frame=screen()
        strip=tab_strip(frame)
        if strip is None:
            stable=None
            return False
        centers,active=strip
        if active==index:
            if arrow and original is None:
                raise RuntimeError("unexpected initial tab before "+name)
            if previous is not None and not changed(previous,frame):
                stable=None
                return False
            if stable is None:
                stable=timer("tab-stable",.5)
            return not stable.left()
        stable=None
        if (arrow and active!=index-1) or (original is not None and active!=original):
            raise RuntimeError("unexpected navigation while opening "+name)
        if original is None:
            original,previous=active,frame
            if arrow:
                click(centers[active],22)
                time.sleep(.35)
                x("key","--clearmodifiers","Right")
                via_key=True
            else:
                click(centers[index],22)
            retry=timer("tab-focus",5)
        elif retry is None or retry.left():
            return False
        else:
            timing["record"]("DIAG GUI select tab directly",active,"target",index)
            click(centers[index],22)
            via_key=False
            retry=None
        return False
    wait("opened "+name,ready,19,"tab")
    return via_key

def tray_service():
    return "org.kde.StatusNotifierItem-%d-1" % app.pid

def menu():
    try:
        return dbus.Interface(bus.get_object(tray_service(),"/StatusNotifierMenu",introspect=False),"com.canonical.dbusmenu")
    except dbus.DBusException:
        return None

def tray_items():
    m=menu()
    if not m:return {}
    try:
        _,layout=m.GetLayout(dbus.Int32(0),dbus.Int32(-1),dbus.Array([],signature="s"),timeout=4)
    except dbus.DBusException:
        return {}
    labels={}
    def walk(node):
        number,props,children=node
        if "label" in props:
            labels[str(props["label"]).replace("_","")]=(number,props)
        for child in children:walk(child)
    walk(layout)
    return labels

def tray_select(label):
    def enabled():
        entry=tray_items().get(label)
        if entry and entry[1].get("enabled",True):
            return entry
    item=wait("tray action available "+label,enabled,22,"tray-menu")
    handle=menu()
    if not handle:
        raise RuntimeError("tray menu disappeared before click")
    deadline=timer("tray-event",7)
    try:
        handle.Event(dbus.Int32(item[0]),"clicked",dbus.Int32(0,variant_level=1),dbus.UInt32(0),timeout=7)
    except dbus.DBusException as error:
        # A click can be delivered even if the reply timed out while frozen.
        # Never resend it. Every caller independently verifies the effect.
        if (error.get_dbus_name() not in ("org.freedesktop.DBus.Error.NoReply","org.freedesktop.DBus.Error.Timeout")
                or not deadline.left() or deadline.reserve==timing["MAX_PAUSE"]):
            raise
        timing["record"]("DIAG tray event reply interrupted, checking result without another click")

def tray_profile(items):
    return ("backup" if "Connected · Backup" in items else
            "primary" if "Connected · Primary" in items else
            "disconnected" if "Disconnected" in items else "pending" if items else "unavailable")

def primary_ready(previous=None):
    items=tray_items()
    profile=tray_profile(items)
    tun=tunnel.exists()
    paths="pending"
    if profile=="primary" and "Disconnect" in items and tun:
        vpn=source("203.0.113.12")
        direct=source("198.51.100.11")
        if (vpn and vpn!="203.0.113.12") or (direct and direct!="10.77.0.1"):
            raise RuntimeError("primary profile used wrong traffic path")
        paths="verified" if vpn and direct else "no-reply"
    if previous is not None and previous!=[profile,tun,paths]:
        previous[:]=[profile,tun,paths]
        timing["record"]("DIAG tray startup",profile,"tun="+str(int(tun)),"paths="+paths)
    return paths=="verified"

def switch_backup():
    # Autostart hides the window. Log only the fixture state, never menu
    # contents or profile data. The server must see the new source address.
    last=None
    def switched():
        nonlocal last
        items=tray_items()
        profile=tray_profile(items)
        tun=tunnel.exists()
        path="pending"
        if profile=="backup":
            path={"198.51.100.11":"vpn","10.77.0.1":"direct","":"no-reply"}.get(source("198.51.100.11"),"unexpected")
        current=(profile,tun,path)
        if current!=last:
            timing["record"]("DIAG tray switch",profile,"tun="+str(int(tun)),"path="+path)
            last=current
        if path in ("direct","unexpected"):
            raise RuntimeError("backup profile used wrong traffic path")
        return tun and path=="vpn"
    tray_select("Backup")
    wait("tray switched to backup",switched,45,"tray-switch")

def registered():
    f=Path.home()/"tray-host"
    return f.exists() and f.read_text()==str(app.pid)

def notices():
    f=Path.home()/"notices"
    return f.read_text().splitlines() if f.exists() else []

def quit_app(label):
    tray_select(label)
    run_check(child_exit(app,20)==0,"clean exit from tray")

def selection_matches(name,data):
    # This X display and its clipboard belong exclusively to the test account.
    # Do not print clipboard contents or the chooser's selection.
    try:
        sel=timing["command"](["xclip","-selection",name,"-out"],timer("selection",1),
                              stdout=subprocess.PIPE,stderr=subprocess.DEVNULL)
    except TimeoutError:
        return False
    return sel.returncode==0 and sel.stdout==data

@contextlib.contextmanager
def clipboard_data(data):
    owner=subprocess.Popen(["xclip","-in","-selection","clipboard","-quiet"],
                           stdin=subprocess.PIPE,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    try:
        with owner.stdin:
            owner.stdin.write(data)
        deadline=timer("clipboard",5)
        while not selection_matches("clipboard",data):
            if owner.poll() is not None or not deadline.left():
                raise RuntimeError("private clipboard not ready")
            time.sleep(.1)
        yield
    finally:
        if owner.poll() is None:owner.terminate()
        owner.wait(timeout=4)

def startup_matches(config,start,connect):
    # This is the disposable desktop account, seeded without restore snapshots.
    # The launcher is created before the settings save finishes. Wait for the
    # confirmed UI state as well so the next click cannot hit a disabled input.
    try:
        data=json.loads((config/"splitway"/"settings.json").read_bytes())["data"]
    except FileNotFoundError:
        return False
    if (data.get("startWithWindows") is not start or data.get("connectOnStart") is not connect
            or not data.get("lastProfileId")):
        return False
    frame=screen()
    strip=tab_strip(frame)
    if not strip or strip[1]!=3:
        return False
    pixels=frame.load()
    # Like the clicks, these samples target the fixed Xvfb display. Require
    # the knob at the correct end of both switches, outside any transition.
    for y,enabled in ((194,start),(258,connect)):
        left=pixels[895,y]
        right=pixels[908,y]
        if enabled:
            if max(left)>48 or not (right[0]>210 and right[1]>145 and right[2]<55):
                return False
        elif not (min(left)>55 and max(left)<115 and min(right)>225):
            return False
    return True

def set_startup(config,enabled):
    launcher=config/"autostart"/"splitway.desktop"
    def saved(start,connect):
        if launcher.exists()!=start:
            return False
        if start:
            lines=launcher.read_text().splitlines()
            if not all(item in lines for item in ("Exec=/usr/bin/splitway --autostart",
                       "Icon="+desktop_id,"StartupWMClass="+desktop_id)):
                return False
        return startup_matches(config,start,connect)
    wait("startup switches ready",lambda:saved(not enabled,not enabled))
    for y in (194,258):
        x("mousemove","--sync",898,y,"sleep","0.15","mousedown",1,"sleep","0.1","mouseup",1,"mousemove",959,719)
        if y==194:
            wait("autostart launcher created" if enabled else "disabling autostart removed the launcher",
                 lambda:saved(enabled,not enabled))
        else:
            wait("connect on start saved "+("on" if enabled else "off"),lambda:saved(enabled,enabled))

def import_controls(frame, file_tab):
    # Fixed 960x720 test display. Locate the active tab and the corresponding
    # button inside the 560 px sheet, never a button behind the dimmed sheet.
    p = frame.load()
    if max(p[178, 350]) > 176 or min(p[208, 350]) < 226 or min(p[750, 350]) < 226:
        return None
    top = next((y for y in range(165, 270) if min(p[208, y]) > 235), None)
    if top is None:
        return None
    tab = 246 if file_tab else 360
    def yellow(x, y):
        r, g, b = p[x, y]
        return r > 195 and g > 130 and b < 100
    line = next((y for y in range(top+78, top+95)
                 if all(yellow(x, y) for x in (tab-18, tab, tab+18))), None)
    if line is None or yellow(360 if file_tab else 246, line):
        return None
    if file_tab:
        # "Choose file" is the solid button below the tab strip.
        center = line + 36
        if any(max(p[x, center+dy]) > 75 for x in (230, 347) for dy in (-11, 11)):
            return None
    else:
        # "From clipboard" occupies the left side of the footer. Its
        # outline distinguishes it from the text field and a disabled form.
        bottom = next((y for y in range(565, 465, -1) if min(p[208, y]) > 235), None)
        if bottom is None:
            return None
        center = bottom - 33
        if (min(p[230, center]) < 210 or max(p[221, center]) > 90 or
                not all(any(max(p[275, y]) < 90 for y in range(edge-2, edge+3))
                        for edge in (center-18, center+18))):
            return None
    return (246, line-16), (302, center)


def import_dialog(label, after_clipboard=False, file_tab=False):
    previous = None
    def ready():
        nonlocal previous
        frame = screen()
        controls = import_controls(frame, file_tab)
        stable = controls and controls == previous
        previous = controls
        if not stable:
            return None
        items = tray_items()
        if "QAFile" in items or ("QAClipboard" in items and not after_clipboard):
            raise RuntimeError("test profile already present before import")
        if not {"Primary", "Backup"} <= items.keys() or (after_clipboard and "QAClipboard" not in items):
            return None
        return frame, *controls
    return wait(label, ready)


def import_clipboard():
    data = b"vless://11111111-2222-4333-8444-555555555555@relay.test:4567?security=tls#QAClipboard"
    last = None
    def imported():
        nonlocal last
        items = tray_items()
        strip = tab_strip(screen())
        state = ("updated" if "QAClipboard" in items else "pending" if items else "unavailable",
                 "profiles" if strip and strip[1] == 1 else "waiting")
        if state != last:
            timing["record"]("DIAG GUI clipboard", *state)
            last = state
        return state == ("updated", "profiles")
    frame, _, button = import_dialog("profile import dialog")
    frame.save(screens/"12-import-ru.png")
    with clipboard_data(data):
        # A relative Tab/Return depends on WebKit's current focus. Send one
        # click to the verified button and never repeat a submitted import.
        click(*button)
        wait("imported a new profile from the real desktop clipboard", imported, 30)


def more_gui():
    global app
    wait("desktop tray registered",registered,17)
    wait("profile list visible in tray",lambda:{"Primary","Backup","Open SplitWay","Quit"}<=tray_items().keys(),20)
    # Settings is still open, Help was dismissed with Escape.
    config=Path(os.environ["XDG_CONFIG_HOME"])
    set_startup(config,True)
    capture("07-startup",3)
    quit_app("Quit")
    marker=len(notices())
    app=subprocess.Popen(["/usr/bin/splitway","--autostart"],stdin=subprocess.DEVNULL)
    wait("hidden instance registered in tray",registered,40)
    previous=[]
    wait("automatic VPN on desktop sign-in",lambda:primary_ready(previous),55,"autostart")
    run_check(True,"primary split path before tray switch")
    run_check(not visible(),"autostart left window hidden")
    wait("desktop connection notification",lambda:"connected" in notices()[marker:],15)
    switch_backup()
    tray_select("Disconnect")
    wait("tray disconnect removed the tunnel",lambda:not tunnel.exists() and source("198.51.100.11")=="10.77.0.1")
    wait("desktop disconnection notification",lambda:"disconnected" in notices()[marker:],15)
    wait("disconnected tray layout",lambda:"Disconnected" in tray_items() and "Disconnect" not in tray_items())
    tray_select("Open SplitWay")
    wait("tray restored the window",visible,35)
    time.sleep(2)
    second=timing["command"](["/usr/bin/splitway"],timer("launch",20),stdin=subprocess.DEVNULL)
    run_check(second.returncode==0 and app.poll() is None and registered(),"second launch focused the existing instance")
    win=x("search","--onlyvisible","--name","[Ss]plit[Ww]ay").splitlines()[-1]
    x("windowfocus","--sync",win)
    open_tab(3,"settings after restore")
    set_startup(config,False)
    click(904,389)
    time.sleep(.5)
    x("key","End","Return")
    wait("Russian interface and tray",lambda:"Выйти" in tray_items(),19)
    time.sleep(2)
    capture("08-settings-ru",3)
    for index,name in enumerate(("09-status-ru","10-profiles-ru","11-rules-ru")):
        open_tab(index,name)
        time.sleep(1.9)
        capture(name,index)
    open_tab(1,"profiles before import")
    time.sleep(1.6)
    click(852,85)
    import_clipboard()
    time.sleep(1.6)
    import_file(win)
    quit_app("Выйти")

def windows(main):
    # GTK can unmap the chooser while xdotool is walking the window tree.
    # An empty search (exit 1) is not evidence that the file was accepted.
    # Require the known parent on this private X display before using a list.
    deadline=timer("windows",5)
    while app.poll() is None:
        try:
            found=set(x("search","--onlyvisible","--name",".").splitlines())
            if main in found:
                return found
        except subprocess.CalledProcessError as err:
            if err.returncode!=1:
                raise
        if not deadline.left():
            raise RuntimeError("no stable X11 window list for the file chooser")
        time.sleep(.15)
    raise RuntimeError("desktop process exited during file import")

def choose_file(main,dialog,path):
    # WebKit maps a GTK window before the location entry can accept input.
    # Never press Return on the default folder or in the main window. Verify
    # the actual selection in the entry via X11 PRIMARY, distinct from the
    # clipboard used in the other import test. Do not log either selection.
    def focused():
        if dialog not in windows(main):
            return False
        try:
            return x("getwindowfocus","-f")==dialog
        except subprocess.CalledProcessError as err:
            if err.returncode!=1:
                raise
            return False

    def selected():
        return selection_matches("primary",os.fsencode(path)) and focused()

    for attempt in range(1,5):
        if dialog not in windows(main):
            raise RuntimeError("native file chooser closed before selection")
        x("windowfocus","--sync",dialog)
        if not focused():
            time.sleep(.3)
            continue
        x("key","--clearmodifiers","ctrl+l")
        time.sleep(.45)
        if not focused():
            continue
        # Typing a prefix such as /run/qa-h lets GTK insert a completion in
        # the middle of the keystrokes, leaving part of a directory suffix.
        # Paste one complete path. PRIMARY below verifies the *field*,
        # independently of the CLIPBOARD that supplied the text.
        x("key","--clearmodifiers","ctrl+a","ctrl+v")
        time.sleep(.45)
        if not focused():
            continue
        x("key","--clearmodifiers","ctrl+a")
        selection=timer("chooser",1.5)
        while selection.left():
            time.sleep(.15)
            if selected():
                run_check(True,"native chooser path verified")
                for submit in range(2):
                    if submit:
                        # The first Return may only have accepted GTK's
                        # completion. Verify the field again before resubmitting.
                        if not focused():
                            break
                        x("key","--clearmodifiers","ctrl+a")
                        time.sleep(.25)
                        if not selected():
                            break
                    x("key","--clearmodifiers","Return")
                    deadline=timer("submit",4)
                    while dialog in windows(main) and deadline.left():
                        time.sleep(.2)
                    if dialog not in windows(main):
                        wait("imported WireGuard through the native file chooser",
                             lambda:"QAFile" in tray_items() and dialog not in windows(main),30)
                        run_check(True,"native chooser accepted the file")
                        return
                break
        os.write(1,f"DIAG native chooser selection not ready, attempt {attempt}\n".encode())
    raise RuntimeError("native chooser did not select the generated file")

def import_file(main):
    # Open a generated WireGuard profile through WebKitGTK's actual file picker.
    path=Path.home()/"QAFile.conf"
    path.write_text(json.loads((Path.home()/"samples.json").read_text())["WireGuard"])
    click(852,85)
    _, tab, _ = import_dialog("profile dialog reopened", after_clipboard=True)
    click(*tab)
    frame, _, button = import_dialog("file import dialog", after_clipboard=True, file_tab=True)
    frame.save(screens/"13-file-ru.png")
    existing=windows(main)
    click(*button)
    added=[]
    def new_window():
        added.clear()
        for w in windows(main)-existing:
            with contextlib.suppress(subprocess.CalledProcessError):
                geom=dict(row.split("=",1) for row in x("getwindowgeometry","--shell",w).splitlines())
                if int(geom["WIDTH"])>=350 and int(geom["HEIGHT"])>=200:
                    added.append(w)
        return len(added)==1
    wait("native file chooser opened",new_window,25)
    with clipboard_data(os.fsencode(path)):
        choose_file(main,added[0],path)
    path.unlink()
    time.sleep(1)
    capture("14-imported-ru",1)

def qr_expired(log,status,age,paused):
    # qr_linux.go closes the window at 60 s and its parent stops it at 70 s.
    # A new test share is only allowed when a witnessed pause crossed the
    # lifetime of a visible window, before the driver could send Escape.
    if not (age>=60 and paused>=5 and 0<=age-paused<44):
        return False
    header=r"=== RUN   TestUbuntuNativeQR\n"
    if status==0:
        return bool(re.fullmatch(header+r"--- PASS: TestUbuntuNativeQR \([\d.]+s\)\nPASS\n",log))
    if status!=1 or age<70:
        return False
    return bool(re.fullmatch(header+r"    lab_linux_test\.go:\d+: native viewer did not finish\n"
                             r"--- FAIL: TestUbuntuNativeQR \([\d.]+s\)\nFAIL\n",log))

def scan_qr(test):
    deadline=timer("qr",44)
    seen=None
    while deadline.left() and test.poll() is None:
        time.sleep(.5)
        try:
            win=x("search","--onlyvisible","--name","SplitWay.*QR").splitlines()[-1]
        except (subprocess.CalledProcessError,IndexError):
            continue
        if not deadline.left():
            break
        if seen is None:
            seen=(deadline.last,deadline.reserve)
            timing["record"]("READY desktop qr-window")
        # This frame stays in memory. A real share may contain credentials.
        out=io.BytesIO()
        screen().save(out,"PNG")
        scan=timing["command"](["zbarimg","--quiet","--raw","--nodbus","-"],timer("decode",8),
                               input=out.getvalue(),stdout=subprocess.PIPE,stderr=subprocess.DEVNULL)
        if scan.returncode:
            continue
        if scan.stdout.strip()!=b"https://feed.test/qa":
            raise RuntimeError("unexpected QR payload")
        if not deadline.left() or deadline.last-seen[0]>=60 or test.poll() is not None:
            break
        try:
            x("windowfocus","--sync",win)
        except subprocess.CalledProcessError:
            break
        if not deadline.left() or deadline.last-seen[0]>=60 or test.poll() is not None:
            break
        x("key","Escape")
        return True,0,0
    if seen is None or not deadline.left():
        raise RuntimeError("native QR could not be decoded")
    return False,deadline.last-seen[0],seen[1]-deadline.reserve

def verify_qr():
    cmd=["/run/qa/desktop-tests","-test.run","^TestUbuntuNativeQR$","-test.v",
         f'-test.timeout={90+timing["MAX_PAUSE"]}s']
    for attempt in (1,2):
        renew=False
        with tempfile.TemporaryFile(dir=frames) as output:
            test=subprocess.Popen(cmd,stdin=subprocess.DEVNULL,stdout=output,stderr=subprocess.STDOUT)
            try:
                escaped,age,paused=scan_qr(test)
                status=child_exit(test,12)
                if escaped and status==0:
                    run_check(True,"native QR decoded and closed with Escape")
                    return
                if attempt==1 and not escaped:
                    output.seek(0)
                    renew=qr_expired(output.read().decode(errors="replace"),status,age,paused)
                if not renew:
                    raise RuntimeError("native QR did not close with Escape")
            finally:
                if test.poll() is None:
                    test.kill()
                    test.wait()
                output.seek(0)
                for line in output.read().decode(errors="replace").splitlines():
                    timing["record"](("PREVIOUS QR " if renew else "")+line)
        timing["record"]("RENEW desktop qr-expired")

def renderer_security():
    # The isolated PID namespace contains only this lab. Do not equate an
    # installed package with a working sandbox; inspect the actual WebView.
    procs=[]
    for p in Path("/proc").glob("[0-9]*"):
        try:
            if p.joinpath("comm").read_text().strip() != "WebKitWebProces":
                continue
            status=dict(line.split(":",1) for line in (p/"status").read_text().splitlines() if ":" in line)
            if status["State"].strip().startswith("Z"):
                continue
            label=(p/"attr/current").read_text().strip() if Path("/sys/module/apparmor").exists() else ""
            procs.append((status,label))
        except (FileNotFoundError,ProcessLookupError):
            continue
    if not procs:
        return False
    for status,label in procs:
        uid=int(status["Uid"].split()[1])
        print("WebKit sandbox",label,"NNP",status["NoNewPrivs"].strip(),"Seccomp",status["Seccomp"].strip(),
              "PID levels",len(status["NSpid"].split()),"caps",status["CapEff"].strip(),flush=True)
        if uid!=os.geteuid() or uid==0 or int(status["CapEff"],16)!=0 or \
           status["NoNewPrivs"].strip()!="1" or status["Seccomp"].strip()!="2" or len(status["NSpid"].split())<2:
            raise RuntimeError("WebKit process isolation check failed")
        if os.environ.get("CHECK_AA")=="1":
            if not label.endswith("(enforce)") or not ("splitway-renderer" in label or "unpriv_bwrap" in label):
                raise RuntimeError("AppArmor did not confine the renderer")
    return True

def wayland_frame(weston):
    # The Xvfb buffer is shared with the compositor. Keep the very frame
    # we inspected instead of reading it again during a repaint.
    stable = None

    def rendered():
        nonlocal stable
        if weston.poll() is not None:
            raise RuntimeError("compositor exited")
        frame = screen()
        strip = tab_strip(frame)
        if (strip is None or strip[1] != 0 or max(frame.getpixel((4,4))) >= 75 or
                min(frame.getpixel((8,142))) <= 155 or max(frame.getpixel((825,79))) >= 95):
            stable = None
            return False
        if stable is None:
            stable = timer("wayland-stable", .8)
        return frame if not stable.left() else False

    return wait("Wayland status screen rendered", rendered, 75)


def wayland():
    """Use a nested Wayland compositor. No input goes to the real session."""
    global app
    name="wayland-splitway"
    endpoint=Path(os.environ["XDG_RUNTIME_DIR"])/name
    weston=subprocess.Popen(["/usr/bin/weston","--backend=x11-backend.so","--renderer=pixman",
                             "--width=960","--height=720","--shell=kiosk-shell.so",
                             "--no-config","--idle-time=0","--socket="+name],
                            stdin=subprocess.DEVNULL)
    try:
        deadline=timer("wayland",24)
        while not endpoint.is_socket() and deadline.left() and weston.poll() is None:
            time.sleep(.2)
        run_check(endpoint.is_socket() and weston.poll() is None,"private Wayland display")
        env=dict(os.environ,GDK_BACKEND="wayland",WAYLAND_DISPLAY=name,XDG_SESSION_TYPE="wayland")
        env.pop("DISPLAY",None)
        env.pop("XAUTHORITY",None)
        # With no X display in the child there is no X11 fallback.
        # Inspect the compositor protocol without copying debug traffic into
        # the report. The temporary file lives only inside the private /run.
        trace=tempfile.TemporaryFile(dir=frames)
        env["WAYLAND_DEBUG"]="client"
        app=subprocess.Popen(["/usr/bin/splitway"],env=env,stdin=subprocess.DEVNULL,stderr=trace)
        def identified():
            if weston.poll() is not None:
                raise RuntimeError("compositor exited")
            # pread leaves the child's descriptor offset unchanged.
            stream=os.pread(trace.fileno(),4<<20,0)
            return ('set_app_id("'+desktop_id+'")').encode() in stream
        wait("Wayland app_id matches launcher",identified,75)
        frame=wayland_frame(weston)
        frame.save(screens/"15-wayland-ru.png")
        wait("Wayland WebKit sandbox",renderer_security,12)
        wait("Wayland tray registered",lambda:registered() and "Выйти" in tray_items(),25)
        quit_app("Выйти")
    except BaseException:
        with contextlib.suppress(Exception):capture("failure-wayland")
        raise
    finally:
        for p in (app,weston):
            if p.poll() is None:
                p.terminate()
                try:p.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
        if "trace" in locals():
            trace.close()

def gui():
    wait("main window opened",visible,50)
    win=x("search","--onlyvisible","--name","[Ss]plit[Ww]ay").splitlines()[-1]
    x("windowfocus","--sync",win)
    # Detect the navigation bar and button in the rendered WebView.
    wait("status screen rendered",lambda:max(screen().getpixel((4,4)))<75 and min(screen().getpixel((8,142)))>155 and max(screen().getpixel((825,79)))<95,55)
    time.sleep(1.7)
    wait("confined WebKit renderer without effective capabilities",renderer_security,12)
    before=capture("01-status",0)
    check_launcher(win)
    click(863,86)
    wait("Connect created the TUN",tunnel.exists,50)
    wait("actual VPN and direct paths",lambda:source("203.0.113.12")=="203.0.113.12" and source("198.51.100.11")=="10.77.0.1")
    time.sleep(4)
    connected=capture("02-connected",0)
    run_check(changed(before),"connected state differs from idle")
    click(863,86)
    wait("Disconnect removed tunnel",lambda:not tunnel.exists(),35)
    wait("direct path restored",lambda:source("203.0.113.12")=="10.77.0.1")
    time.sleep(2)
    keyboard=False
    for index,name in enumerate(("03-profiles","04-rules","05-settings"),1):
        used_key=open_tab(index,name,arrow=True)
        keyboard=keyboard or used_key
        time.sleep(2.1)
        prev=capture(name,index)
    run_check(keyboard,"keyboard tab navigation")
    click(895,26)
    wait("help opened",lambda:changed(prev),15)
    capture("06-help")
    x("key","Escape")
    time.sleep(1)
    run_check(app.poll() is None,"window stayed responsive")

if __name__=="__main__":
    frames=Path.home()/"display"
    report=Path(os.environ["SW_REPORT"])
    screens=report/"screens"
    screens.mkdir(mode=0o700,exist_ok=True)
    os.environ.update(GDK_BACKEND="x11",GSK_RENDERER="cairo",LIBGL_ALWAYS_SOFTWARE="1",
                      WEBKIT_DISABLE_DMABUF_RENDERER="1",NO_AT_BRIDGE="1",GTK_A11Y="none",GDK_SCALE="1",GDK_DPI_SCALE="1")
    bus=dbus.SessionBus()
    app=subprocess.Popen(["/usr/bin/splitway"],stdin=subprocess.DEVNULL)
    try:
        gui()
        more_gui()
    except BaseException:
        with contextlib.suppress(Exception):
            if visible():
                capture("failure")
            else:
                timing["record"]("DIAG GUI window hidden or absent, no failure screenshot")
        raise
    finally:
        if app.poll() is None:
            app.terminate()
            try:app.wait(timeout=6)
            except subprocess.TimeoutExpired:
                app.kill()
                app.wait()
    verify_qr()
    wayland()
