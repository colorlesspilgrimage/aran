# US pack

`pack.yaml` is the US jurisdiction pack (v1 skeleton, `reviewed: false` until
counsel signs off). `templates/*.md` are the letter templates referenced by its
escalation ladder.

## State rules

`states` is intentionally `{}`. Limitation periods, small-claims limits and
interest rates are legal facts; each value must be sourced from primary
authority and counsel-reviewed before it is added to `pack.yaml`.

## Template placeholders

Templates use the restricted placeholder syntax only: `{{name}}` (double
braces around a dotted name). No conditionals, loops, operators or expressions.
A missing or empty slot fails the render.

Allowlist (the only placeholders a US pack template may use):

| Placeholder | Meaning |
|---|---|
| `creditor.name` | Claimant/creditor legal name |
| `creditor.address` | Claimant/creditor postal address |
| `debtor.name` | Debtor/respondent name |
| `debtor.address` | Debtor/respondent postal address |
| `invoice.number` | Invoice reference |
| `invoice.date` | Invoice issue date |
| `amount_outstanding` | Amount currently outstanding, formatted for display |
| `due_date` | Date payment was due |
| `today` | Date the document is rendered |
| `disclaimer` | Rendered disclaimer line; always the last line |

Templates must not name statutes, cite case law, quote interest or fee rates,
or use threatening language. Every template ends with `{{disclaimer}}` on its
own line.
