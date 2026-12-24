"""Package the Debian archive and offline fixtures, not a local build tree."""
import base64
import gzip
import hashlib
import io
import os
import re
import subprocess
import sys
import tarfile
from pathlib import Path, PurePosixPath

stage,version,out=sys.argv[1:]
stage,out=Path(stage),Path(out)
epoch=int(os.environ["SOURCE_DATE_EPOCH"])
def digest(buf):
    return hashlib.sha256(buf).hexdigest()

sums=[]
archive=subprocess.check_output(["ar","p",str(stage/"client.deb"),"data.tar.gz"])
with tarfile.open(fileobj=io.BytesIO(archive),mode="r:gz") as pkg:
    for m in pkg:
        if m.isfile():
            p=PurePosixPath(m.name)
            assert p.parts[0]=="usr" and ".." not in p.parts
            # Ubuntu Base and minimized images may use dpkg path-exclude for
            # documentation. Always verify all executable files and units.
            if p.parts[:3] == ("usr","share","doc"):
                continue
            sums.append(digest(pkg.extractfile(m).read())+"  "+str(p))
assert len(sums)>=8
(stage/"installed.sha256").write_text("\n".join(sorted(sums))+"\n")
buf=io.BytesIO()
with gzip.GzipFile(fileobj=buf,mode="wb",mtime=epoch,compresslevel=6) as gz:
    with tarfile.open(fileobj=gz,mode="w",format=tarfile.GNU_FORMAT) as tar:
        for p in sorted(stage.iterdir()):
            assert p.is_file() and not p.is_symlink()
            if p.suffix==".sh":
                subprocess.run(["bash","-n",str(p)],check=True)
            if p.suffix==".py":
                compile(p.read_bytes(),p.name,"exec")
            data=p.read_bytes()
            m=tarfile.TarInfo(p.name)
            m.mode=0o755 if p.suffix==".sh" or p.suffix=="" else 0o644
            m.size=len(data)
            m.mtime=epoch
            tar.addfile(m,io.BytesIO(data))
payload=buf.getvalue()
header=Path(__file__).with_name("bundle.sh").read_text().replace("@VERSION@",version)
if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*",out.name):
    raise ValueError("Expected a simple script filename for the help text")
header=header.replace("@SCRIPT@",out.name)
header=header.replace("@PAYLOAD_SHA256@",digest(payload))
assert header.endswith("\n__SPLITWAY_PAYLOAD__\n")
temp=stage/"result.sh"
with temp.open("wb") as stream:
    stream.write(header.encode())
    for i in range(0,len(payload),57*64):
        stream.write(base64.b64encode(payload[i:i+57*64])+b"\n")
temp.chmod(0o755)
temp.replace(out)
print(digest(out.read_bytes()),out)
