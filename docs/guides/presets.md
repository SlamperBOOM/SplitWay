# Use routing presets in Splitway

[Русский](presets.ru.md) · [All guides](../../README.md#guides)

Choose where listed traffic should go first. Several profiles can share one policy. To test a preset on one profile, create a separate policy.

| Goal | Preset | Policy |
| --- | --- | --- |
| Reach Russian sites directly | `ru-direct` | Blacklist |
| Route Russian IPv4 ranges directly | `ru-ip` | Blacklist |
| Tunnel the listed services blocked in Russia | `blocked-in-ru` | Whitelist |

1. In **Rules**, open the policy and click **Connect a preset…**.
2. Choose a preset and check its direction. Switching policy modes reverses the effect of the same entries. Click **Connect**.
3. In **Profiles**, assign the policy to your profile. [Check](check-route.md) one listed address and one unlisted address.

For a single site, start with [domain rules](split-tunneling.md#domains). The `ru-ip` preset covers entire ranges that may also host services from other countries.

To remove a preset, choose **Disconnect** for that list in the policy. Verify the result with a new connection.
