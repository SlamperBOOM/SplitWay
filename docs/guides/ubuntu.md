# Install Splitway on Ubuntu Desktop

[Русский](ubuntu.ru.md) · [All guides](../../README.md#guides)

The beta targets Ubuntu Desktop 24.04 and 26.04 LTS on x86-64.
The VPN changes routes and DNS for the whole machine. Give only trusted users access to the `splitway` group.

1. Download `splitway_X.Y.Z_amd64.deb` from [Releases](https://github.com/SlamperBOOM/SplitWay/releases).
2. If upgrading, disconnect the VPN and quit Splitway from the tray menu.
3. Open a terminal in the download folder under your usual account. Replace the example filename with the name of your package.

```bash
sudo apt install ./splitway_1.4.2_amd64.deb
sudo usermod -aG splitway "$USER"
```

Sign out of Ubuntu and sign back in. Run `splitway --version` to check the installation.
Launch Splitway from the applications menu as your regular user. [Add a WireGuard profile](wireguard.md) or import your provider's configuration.
On **Status**, select the profile and click **Connect**.

## If the client cannot start a connection

- Run `id -nG` and look for `splitway`. If it is missing, sign out of the entire desktop session and sign back in.
- If the client cannot read your keys, unlock a Secret Service keyring such as GNOME Keyring.

[Linux implementation and application rules (Russian)](../../packaging/linux/README.md)
