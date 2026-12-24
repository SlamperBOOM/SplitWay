"""Executed only as the regular desktop user, after the checks have finished."""
import os
import subprocess
import sys
from pathlib import Path

assert os.geteuid() > 0
home=Path.home()
report=Path(sys.argv[1]) / "index.html"
if not Path(os.environ["XDG_RUNTIME_DIR"], "bus").is_socket():
    print("Графическая сессия недоступна. Откройте отчёт вручную.")
    sys.exit(0)

try:
    lines=subprocess.check_output(["systemctl","--user","show-environment"],timeout=6,
                                  text=True,stderr=subprocess.DEVNULL).splitlines()
except (subprocess.SubprocessError,OSError):
    print("Не удалось определить дисплей. Откройте отчёт вручную.")
    sys.exit(0)
for line in lines:
    k,sep,v=line.partition("=")
    if sep and k in {"DISPLAY","XAUTHORITY","WAYLAND_DISPLAY","XDG_SESSION_TYPE",
                     "XDG_CURRENT_DESKTOP","XDG_DATA_DIRS","LANG","LANGUAGE"}:
        os.environ[k]=v
if not (os.getenv("DISPLAY") or os.getenv("WAYLAND_DISPLAY")):
    print("Откройте index.html в графической сессии Ubuntu.")
    sys.exit(0)

def start(*cmd):
    try:
        subprocess.Popen(cmd,cwd=home,start_new_session=True,stdin=subprocess.DEVNULL,
                         stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,close_fds=True)
    except OSError:
        print("Не удалось открыть",cmd[0])

# Don't implicitly start a real connection if this is a second QA run on an
# existing installation with user-owned preferences.
if sys.argv[2]=="1" and not (home/".config"/"splitway").exists():
    start("/usr/bin/splitway")
if report.is_file():
    start("/usr/bin/xdg-open",str(report))
