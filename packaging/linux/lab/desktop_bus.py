"""Minimal GNOME notification host and tray watcher in the lab's own user bus."""
import os
import time
from pathlib import Path
import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

assert os.geteuid()>0 and str(Path.home())=="/run/qa-home"
DBusGMainLoop(set_as_default=True)
bus=dbus.SessionBus()
notices="org.freedesktop.Notifications"
watch="org.kde.StatusNotifierWatcher"

class Notifications(dbus.service.Object):
    count=0
    @dbus.service.method(notices,in_signature="susssasa{sv}i",out_signature="u")
    def Notify(self,app,replaces,icon,summary,body,actions,hints,expiry):
        if (app!="SplitWay" or icon!="com.splitway.SplitWay" or
                hints.get("desktop-entry")!="com.splitway.SplitWay" or summary!="SplitWay"):
            (Path.home()/"bad-notification").touch()
            return 0
        self.count+=1
        # A cold shell may claim the bus name several seconds before its
        # first Notify reply. This host exists only on the private test bus.
        if self.count==1:
            time.sleep(5)
        if app=="SplitWay" and summary=="SplitWay":
            # Never include arbitrary text or conf data in the test report.
            category={"VPN connected.":"connected","VPN disconnected.":"disconnected",
                      "VPN подключён.":"connected","VPN отключён.":"disconnected",
                      "Desktop notifications are working.":"sample",
                      "Уведомления SplitWay работают.":"sample"}.get(body,"other")
            with (Path.home()/"notices").open("a") as out:
                print(category,file=out)
        return self.count

    @dbus.service.method(notices,in_signature="",out_signature="as")
    def GetCapabilities(self):
        return ["body","actions"]

    @dbus.service.method(notices,in_signature="",out_signature="ssss")
    def GetServerInformation(self):
        return ("SplitWay QA","local","1","1.2")

class Watcher(dbus.service.Object):
    @dbus.service.method(watch,in_signature="s",out_signature="",sender_keyword="sender")
    def RegisterStatusNotifierItem(self,item,sender=None):
        service=sender if item.startswith("/") else item
        pid=bus.get_object("org.freedesktop.DBus","/org/freedesktop/DBus").GetConnectionUnixProcessID(service,dbus_interface="org.freedesktop.DBus")
        if os.readlink(f"/proc/{pid}/exe")=="/usr/bin/splitway":
            (Path.home()/"tray-host").write_text(str(pid))

a=dbus.service.BusName(notices,bus,do_not_queue=True)
b=dbus.service.BusName(watch,bus,do_not_queue=True)
class Portal(dbus.service.Object):
    count=0
    # Report unsupported interfaces explicitly on Ubuntu Desktop. Do not
    # forward any request from the test bus to the user's real portal.
    @dbus.service.method("org.freedesktop.DBus.Properties",in_signature="ss",out_signature="v")
    def Get(self,interface,name):
        if name=="version" and interface in ("org.freedesktop.host.portal.Registry","org.freedesktop.portal.Inhibit"):
            return dbus.UInt32(0)
        raise dbus.exceptions.DBusException("Unknown property",name="org.freedesktop.DBus.Error.UnknownProperty")

    @dbus.service.method("org.freedesktop.portal.OpenURI",in_signature="ssa{sv}",out_signature="o")
    def OpenURI(self,parent,uri,options):
        expected="https://github.com/SlamperBOOM/SplitWay"
        if parent or options or self.count>=2 or uri!=expected+("","/releases/tag/v1.2.3")[self.count]:
            raise dbus.exceptions.DBusException("Unexpected URL")
        self.count+=1
        return dbus.ObjectPath("/org/freedesktop/portal/desktop/request/test/"+str(self.count))

c=dbus.service.BusName("org.freedesktop.portal.Desktop",bus,do_not_queue=True)
objects=(Portal(c,"/org/freedesktop/portal/desktop"),Notifications(a,"/org/freedesktop/Notifications"),Watcher(b,"/StatusNotifierWatcher"))
(Path.home()/"bus-ready").touch()
GLib.MainLoop().run()
