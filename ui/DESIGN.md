---
version: alpha
name: aran
description: Light-theme accounts-receivable workbench for small-business finance staff. A dark pine navigation rail, a cool paper workspace, hairline panels, and role-coloured case states.
colors:
  ink-950: "#0f211b"
  ink-900: "#142a22"
  ink-700: "#1d3c30"
  ink-accent: "#9fd3ba"
  paper: "#f1f4f1"
  surface: "#ffffff"
  surface-subtle: "#f7f9f7"
  line: "#d5ddd7"
  line-strong: "#78877f"
  text: "#13211b"
  text-secondary: "#3f5048"
  text-muted: "#5b6b63"
  on-ink: "#f3f8f5"
  on-ink-muted: "#a9bdb4"
  accent: "#165c46"
  accent-hover: "#0e4736"
  on-accent: "#ffffff"
  good-fg: "#12583a"
  good-bg: "#e2f1e7"
  good-line: "#b2d4c1"
  attention-fg: "#77470a"
  attention-bg: "#fbf0da"
  attention-line: "#e4c58a"
  serious-fg: "#922a22"
  serious-bg: "#fae8e5"
  serious-line: "#e4b0a9"
  active-fg: "#1c4c73"
  active-bg: "#e6eff7"
  active-line: "#b4ccdf"
  neutral-fg: "#3d4b45"
  neutral-bg: "#ecf0ed"
  neutral-line: "#cbd3ce"
  focus: "#1f7a5a"
  error-fg: "#922a22"
  error-bg: "#fae8e5"
  error-line: "#e4b0a9"
  skeleton: "#e4eae6"
typography:
  caption:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 0.75rem
    lineHeight: 1.35
  small:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 0.8125rem
    lineHeight: 1.35
  body:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 0.9375rem
    fontWeight: 400
    lineHeight: 1.5
  section:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 1.0625rem
    fontWeight: 600
    lineHeight: 1.35
  page:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 1.375rem
    fontWeight: 600
    lineHeight: 1.15
  figure:
    fontFamily: "ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: 1.75rem
    fontWeight: 600
    lineHeight: 1.15
  mono:
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace"
    fontSize: 0.8125rem
    lineHeight: 1.35
rounded:
  sm: 3px
  md: 5px
  full: 999px
spacing:
  "1": 4px
  "2": 8px
  "3": 12px
  "4": 16px
  "5": 24px
  "6": 32px
  "7": 48px
  "8": 64px
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    rounded: "{rounded.sm}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    rounded: "{rounded.sm}"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    rounded: "{rounded.sm}"
  panel:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.md}"
  badge:
    textColor: "{colors.neutral-fg}"
    backgroundColor: "{colors.neutral-bg}"
    rounded: "{rounded.sm}"
  notice:
    textColor: "{colors.attention-fg}"
    backgroundColor: "{colors.attention-bg}"
    rounded: "{rounded.sm}"
  kpi:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.md}"
---

## Overview

aran is an accounts-receivable workbench for small-business finance people. They open it at a desk in daylight to answer two questions quickly: what is owed, and where each case stands. The interface is in Operate mode: calm, trustworthy, and dense but legible.

Direction chosen for this build (no separate user pick): a **ledger bench** — a fixed dark pine rail carries organization, navigation, and account; the workspace is cool pale paper with white hairline panels; one bottle-green accent marks primary actions and links; colour is otherwise spent on case state. It refuses the generic SaaS shell on one side and marketing-page decoration on the other.

## Colors

Neutrals are cool paper and ink, not warm cream. The accent is reserved for primary buttons, links, the active navigation item, and the focus ring.

State colour is a five-role vocabulary applied as tinted text, background, and border, always with a visible text label and dot:

- **good:** `paid_on_time`, `paid_late`.
- **attention:** `past_due`, `ptp_active`, `disputed`.
- **serious:** `escalated`, `referred`.
- **active:** `contact_discovery`, `in_contact`, `negotiating`, `settlement_pending`.
- **neutral:** `open`, `on_hold`, `settled`, `written_off`, `void`.

Text pairs meet 4.5:1; control borders and the focus ring meet 3:1 against their surfaces. Never signal state by colour alone.

## Typography

One system sans carries headings, labels, body, and controls; headings use 600 at fixed rem steps, with no fluid sizing. `page` is the page title, `figure` is the outstanding-money figure, `section` is panel titles, `small` is table and control text, `caption` is metadata, tags, and errors.

Monospace is limited to data: record ids, event tags, and the money figure's tabular numerals. Apply tabular numerals to all money, counts, dates, and times.

Body and supporting prose stay under 68ch; helper and empty-state text stays under 52ch.

## Layout

The app shell is a 236px sticky rail beside a fluid workspace capped at 1160px, padded with space steps 6/8 on desktop and 5/7 on mobile. Below 820px the rail becomes a wrapped top bar and the shell stacks; below 980px form and detail two-column layouts collapse to one column; below 560px paired form fields stack and touch controls grow to 44px.

Two-column work surfaces use a content column plus a 300px note column (invoice form, import page) or a 1fr/1.4fr money hero above a two-column work grid: a main column (thread, payments, timeline) beside a 300px aside (approvals, contacts, case details). The dashboard pairs a KPI row of sibling panels (auto-fit, 168px minimum) above stacked aging and recent-case panels. Settings content sits in a single 760px column with the tab bar above it. Leave more space above a heading than below it. Tables keep all columns and scroll horizontally on narrow screens rather than hiding data.

## Shapes

Controls, badges, tags, and buttons use the small radius; panels use the medium radius. Badges are compact rectangular tags with a leading dot, not pills. Depth comes from the paper ground, surface tints, and hairline borders; no shadow or glow carries hierarchy.

## Voice & Content Strategy

Plain B2 English, sentence case, no exclamation marks, no slogans, no emoji. Buttons are two to four words naming action and object: "Send sign-in code", "New invoice", "Create invoice", "Save debtor". State names read as lowercase phrases ("past due", "paid on time"), not enum values.

Errors name the problem and the recovery next to the field that caused it, and strip error codes from user-facing text. Empty states teach the next step and offer at most one primary action. Loading states use static skeletons with a status label, not spinners. Dates show as `Mmm D, YYYY`; timestamps split into date and time; money uses the invoice currency through locale formatting; raw ids render as-is in monospace.

## Components

- **Buttons:** one primary per view; secondary for cancel or neutral actions; quiet for inline dismissal. Full-row list choices are buttons, not styled links.
- **Form fields:** visible label above the control, hint after the error, error directly under the input with `aria-invalid` and `aria-describedby`. Submit focuses the first invalid field. The debtor picker is a labelled select; adding a debtor happens inline without a modal.
- **Panels:** sibling panels on the paper ground; never nest cards. Section titles sit inside the panel at the top.
- **Table:** subtle header tint, hairline row separators, hover tint, right-aligned numeric columns, case id as the row link with opened date beneath.
- **Timeline:** a 132px time column beside the transition ("open → past due"), event tag, actor, and reason; entries separated by hairlines, newest last. No vertical rail or one-sided bar.
- **Thread:** messages in chronological order inside the case's Thread panel; outbound messages sit left on `surface-subtle`, inbound messages sit right on `neutral-bg` with a `neutral-line` border, so direction never relies on colour alone. Each message leads with its direction ("To debtor", "From debtor"), a humanised status tag ("Delivered", "Received", "Draft"), and the timestamp, then subject and body.
- **Record list:** approvals, contacts, promises, and settlements share one compact list pattern: hairline-separated items with a title row (title plus tone badge) and caption metadata. Approval actions sit below the item; only pending approvals show Approve and Refuse.
- **KPI row:** dashboard metrics are sibling panels, not nested cards: caption label, `page`-sized figure with tabular numerals, caption hint. No colour-coding of metrics; the figure carries the emphasis.
- **Notice:** an inline attention panel (`attention-bg`, `attention-line`, `attention-fg`) with a badge and a short explanation, used when the legal pack is unreviewed. Prose inside stays under 68ch.
- **Tabs:** settings sections use a horizontal tab bar with a hairline underline; the selected tab takes the accent colour and a 2px bottom border. Arrow keys, Home, and End move between tabs.
- **Ladder editor:** reminder ladder rows are a five-column grid (level, days after due, template, channel, remove). Column labels appear once above the rows on wide screens; below 720px each row becomes a bordered block with a visible label above every field. The last remaining rung cannot be removed.
- **Read-only fields:** inputs whose value comes from elsewhere (jurisdiction) use the subtle surface fill and muted text rather than editing affordance.
- **States:** every async surface has loading, error with "Try again", and empty states; errors use `role="alert"`. Inline success confirmations use a `role="status"` line in `good-fg`. Focus rings are a 2px outline offset 2px, or an inset outline on form controls.
- **Agent panel:** the autonomy selector saves on change; the last run reads as a small facts row (outcome badge, cost in dollars, model calls) above a compact run list. Model calls group by task in native `details`/`summary` disclosures, collapsed by default, with prompt version, token counts, and cost on each row.
- **Mandate panel:** current mandate facts and version badge sit above a newest-first history list; editing opens an inline form whose save creates a new version and reports the version in the status line.
- **Negotiation panel:** each settlement is a record-list item with a state badge and only shows Accept while proposed and Void until voided or completed. The proposal form uses a three-column instalment row grid (amount, due date, remove). The mandate check result sits on the panel ground between hairlines, not inside a nested card, and shows the floor, written-off amount, reasons list, and a notice when approval is needed. Installment schedules render as a compact table under their settlement.
- **Disputes panel:** open disputes show a compact resolution form with Outcome, Note, and one Resolve action; the list uses the same record pattern and state badges.
- **Documents panel:** a Document kind select and Generate action sit above a record list where each document carries a short sha256, template tag, and approval badge; opening a document fetches its plain text into a monospaced `pre` block on the panel ground. Building a bundle reports its full sha256 in a status line, and the limitation deadline is a caption line above the actions.
- **Approval payload:** inside a pending approval item, the payload renders as a definition list of readable field labels, with `*_cents` amounts as money, reasons as a bulleted list, and draft subject/body as labelled text. A "Why this needs you:" line derived from the approval kind precedes the recommendation, and only pending items show a Note field with Approve and Refuse.
- **Secrets and settings sections:** provider, mailbox, and discovery sections use the settings panel pattern with an inline form under the list. Secret fields are password inputs, always start blank, and their saved state is shown only as a has-secret badge or helper text; values are never rendered back. OAuth provider kinds show the subscription terms notice and require the terms checkbox before save. Table row actions are small secondary/quiet buttons.
- **Native disclosure:** collapsible groups (model calls by task) use `details`/`summary` rather than custom toggles, so they stay keyboard reachable without extra script.

## Do's and Don'ts

- Don't add decorative gradients, glass blur, glow effects, or the purple-gradient look.
- Don't add emoji, icon libraries, or unicode glyphs as icons; the only mark is the authored ledger SVG.
- Don't add animation or transitions unless they communicate a state change.
- Don't use pill-shaped badges, nested cards, or a coloured bar down one side of a rounded box.
- Don't use uppercase or letter-spaced micro-labels; sentence case does the work.
- Don't put marketing copy, hero imagery, or fake navigation items in the workbench.
