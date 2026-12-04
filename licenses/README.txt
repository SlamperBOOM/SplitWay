CustomVPNClient: third-party components and their licences
============================================================

CustomVPNClient ships the following third-party components. Each one keeps its
own licence. The client makes no network call to fetch any of this.

Component                     Files                               Licence file
---------------------------   ---------------------------------   ------------------------------------------
sing-box 1.14.4               engines\sing-box\sing-box.exe,      sing-box-LICENSE.txt, GPL-3.0.txt
                              libcronet.dll                       (GPL-3.0-or-later; separate process)
OpenVPN 2.7.9 (I001)          engines\openvpn\openvpn.exe,        OpenVPN-COPYING.txt, OpenVPN-COPYRIGHT.GPL.txt
                              tapctl.exe                          (GPL-2.0; separate processes)
OpenSSL 3                     libcrypto-3-x64.dll,                OpenSSL-LICENSE.txt (Apache-2.0)
                              libssl-3-x64.dll
pkcs11-helper                 libpkcs11-helper-1.dll              pkcs11-helper-COPYING.BSD.txt (BSD)
Microsoft Visual C++ runtime  vcruntime140.dll                    VCRUNTIME-NOTICE.txt
ovpn-dco-win 2.8.15           engines\ovpn-dco\ovpn-dco.*         ovpn-dco-win-COPYRIGHT.MIT.txt (MIT)
Wintun 0.14.1                 wintun.dll                          Wintun-LICENSE.txt (prebuilt binaries licence)
amneziawg-go                  linked into vpnsvc.exe              amneziawg-go-LICENSE.txt (MIT)
wireguard-windows (winipcfg)  linked into vpnsvc.exe              wireguard-windows-COPYING.txt (MIT)
tailscale/wf (patched copy)   linked into vpnsvc.exe              tailscale-wf-LICENSE.txt (BSD-3-Clause)

Source code for the GPL components: see SOURCE-OFFER.txt.
