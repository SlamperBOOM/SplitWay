# Split tunneling by application and domain on Windows 11

[Русский](split-tunneling.ru.md) · [All guides](../../README.md#guides)

A Splitway policy can include both apps and domains. First, choose how to route traffic
that falls outside the list.

| Policy | Matches a rule | No match |
| --- | --- | --- |
| Whitelist | Through the VPN | Direct |
| Blacklist | Direct | Through the VPN |

Open **Rules → + New policy**, enter a name and choose the list type.
Editing an existing policy affects every profile that uses it. Switching the list type
keeps the rules and reverses their effect.

## Applications

Click **Application…** and select the executable. To find it, start the app,
right-click its process in Task Manager and choose **Open file location**.
If the app uses a separate launcher, check both paths.

A rule usually covers the entire folder and its subfolders. For example, selecting
`C:\Program Files\Example\app.exe` also covers
`C:\Program Files\Example\tools\helper.exe`. For files directly in a drive root,
directly in a top-level folder or anywhere under `C:\Windows\`, only the selected file matches.

An update can move an app into a new versioned folder. If Splitway flags a missing file,
add the new path and remove the old rule. If a Windows service handles a download for
the app, use a rule for the destination domain or IP address.

## Domains

In the policy, choose **File → Paste domains…**. Enter names separated by commas
or line breaks and click **Add rules**.

| Entry | Matches |
| --- | --- |
| `example.com` | The base domain only |
| `login.example.com` | This specific subdomain only |
| `*.example.com` | All subdomains, excluding `example.com` itself |

To cover the base domain and its subdomains, add both lines.

```text
example.com
*.example.com
```

Rules apply to the entire host. You can't select a page by its path, such as `/account`.
If sign-in or downloads use a separate domain, check that domain too.

Splitway learns subdomains from DNS responses. It may miss a domain if the app uses
its own encrypted DNS or connects directly to an IP address. Sites that share an IP
address may take the same route. See [limits of domain rules](../user-guide.md#limits-of-domain-rules).

## Apply and check the rules

1. Under **Profiles**, select the policy in your profile's **Rules** field.
   Without a policy, all internet traffic uses the VPN.
2. On **Status**, select the profile. Enter an address or click **Choose app…**,
   then click **Check**. Compare a listed app or address with an unlisted one.
3. Click **Connect**. If you're already connected, wait a few seconds after editing the rules
   and open a new connection. Existing connections keep their original route.

Application rules take priority over domain rules. For example, adding a browser to a whitelist
sends all its traffic through the VPN. To select sites by domain, remove the browser rule.
If the route differs from what you expected, [check which rule matched](check-route.md).
