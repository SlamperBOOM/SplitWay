# Feature Specification: Bulk Domain Import and Policy Sharing

**Status**: Draft

**Created**: 2026-12-10

## User Story 1 — Import comma-separated domains (P1)

As a user with a list of domains, I can paste it into the selected policy or open it as a text file so that each domain becomes a separate rule.

**Independent test**: Paste `challenges.cloudflare.com, statsigapi.net, featuregates.org, sentry.io, intercom.io, intercomcdn.com` into an empty policy. The list shows six domain rules and the import result reports six additions.

1. A list can mix comma-separated domain rows and existing single-rule rows and use LF or CRLF. Trim spaces around entries, ignore empty comma slots and skip duplicates after normalization.
2. Comma-separated rows accept hostnames and wildcard hostnames. An invalid entry reports its original line and position while valid entries are imported. A trailing ` # comment` on a comma-separated row applies to each imported rule from that row.
3. Paste appends to the selected policy. The current text-file append, confirmed replace and export actions remain available. Existing text syntax for single domains, IPs, CIDRs, application paths and comments keeps its meaning, including commas in paths and comments.
4. The list refreshes on success. Imports into a policy used by the active session follow the existing live-update flow.

## User Story 2 — Share a policy file (P2)

As a user, I can export a policy and send the file to someone else. The recipient can import it and use the same policy type and portable rules.

**Independent test**: Export a whitelist containing a domain, wildcard, IP, CIDR, and application rule. Check that the exporter reports one omitted rule. Import the file into a fresh store and verify the whitelist and its four portable rules. Import it again and verify it creates another policy.

1. Export one selected policy as a versioned `.splitway-policy` JSON file with its name, type, and domain, wildcard, IP and CIDR rules, including their comments and order. Carry applied preset rules as a snapshot so the same destinations work offline on the recipient's machine.
2. Omit application rules entirely. When the exporter omits any, show the count before saving and allow cancellation. A policy with only application rules can be exported as a policy with an empty list after this confirmation.
3. Import creates a new policy with its own rule list and new IDs, even when the name already exists. The UI selects it. The user can assign it to a profile explicitly.
4. A malformed or unsupported file reports an error and creates no policy. Reject files that include application rules or violate the existing rule limits. The format carries no profile associations, connection credentials, or internal policy or list IDs.
5. Policy files are available from the Policies view. Import is accessible when there are no policies. Export is available for the selected policy. The policy-sharing actions use their own file format and controls alongside the existing plain-text actions.

## Verification

- Write and observe failing tests for the text grammar and policy-file parser and validation before implementation.
- Cover append and confirmed file replace through IPC, an offline policy round trip with presets and omitted application rules, and validation and storage failures.
- In the Windows lab, verify the expected direct and VPN egress for a listed target and an unlisted control after importing rules and after explicitly applying an imported policy. Distinct public IPv4 exits observed by the HTTPS probes are sufficient for this feature.
