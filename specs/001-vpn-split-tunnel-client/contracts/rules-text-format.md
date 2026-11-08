# Contract: Rule List Text Format

Used by `rules.import` and `rules.export` (FR-012). UTF-8, one rule per line, LF or CRLF.

## Grammar

```text
line      = blank | comment | rule [ ws "#" text ]
comment   = "#" text
rule      = domain | wildcard | ip | cidr | app
domain    = hostname                     ; example.com
wildcard  = "*." hostname                ; *.example.com
ip        = IPv4 | IPv6                  ; 203.0.113.7
cidr      = IP "/" prefix                ; 10.0.0.0/8
app       = "app:" absolute-path         ; app:C:\Games\game.exe
```

- A trailing `# text` becomes the rule's `comment`.
- Rules are normalized as in [data-model.md](../data-model.md); duplicates after normalization are skipped and counted.
- Paths with spaces are allowed after `app:` without quotes (the rest of the line, up to an optional ` #` comment, is the path).

## Import result

`{added, skipped, errors:[{line, message}]}`. Invalid lines never abort the import; valid lines are added (`append`) or replace the list (`replace`). Error messages name the problem: `invalid CIDR prefix`, `relative path not allowed`, `wildcard must start with "*."`, `hostname too long`.

## Export

Rules are written grouped by kind in precedence order (apps, IPs, domains, wildcards, CIDRs), each group sorted, with comments preserved. Export followed by import into an empty list MUST yield an identical list (round-trip test).

## Examples

```text
# banking
mybank.example
*.mybank.example   # includes api.mybank.example
10.20.0.0/16
2001:db8::/32
app:C:\Program Files\Game\game.exe
```

## Tests (written first)

Table-driven parser tests in `internal/rules/parse_test.go` over `tests/testdata/rules/*.txt`: valid lines per kind, each invalid case with expected line number and message, 5,000-line performance bound (SC-005), and the round-trip property.
