# Integrator 41 audit intake — 2026-11-28

This is ledger and file work only. No builds, tests, gates, Pueue tasks, merges, daemon operations or remote Git actions ran. Findings are report-backed readings, not fresh reproductions. Unlabelled operational documentation contradictions were classified medium at intake; cosmetic wording and explicitly low findings were not promoted. No target was achieved.

Owner decisions and live-use holds: T48, T67, T74, T75. No policy choice was made. Context-only verdict notes do not choose those contracts.

## Filed findings

| Target | Desired state |
|---|---|
| 🎯T90 | Published documentation accurately states the contract for “--template default selects a built-in deck.” |
| 🎯T91 | Published documentation accurately states the contract for “NOTICE lists gopkg.in/yaml.v3 at v3.0.0-20200313102051-9f266ea9e77c and golang.org/x/sys at v0.41.0.” |
| 🎯T92 | Regression coverage for “Browser journeys that can fail are not part of the gate” rejects the cited wrong behavior |
| 🎯T93 | Regression coverage for “Hygiene evidence fails when the claim it states is false” rejects the cited wrong behavior |
| 🎯T94 | Regression coverage for “The document page's style and image CSP directives are the ones the test names” rejects the cited wrong behavior |
| 🎯T95 | Regression coverage for “Math placeholder substitution is done by the product, and the round-trip test is not that substitution” rejects the cited wrong behavior |
| 🎯T96 | Regression coverage for “A dollar sign inside inline code stays in the ADF code span” rejects the cited wrong behavior |
| 🎯T97 | Regression coverage for “The release anchor check fails when the named heading is not the destination” rejects the cited wrong behavior |
| 🎯T98 | Regression coverage for “The skip census exempts a skip only when the skip reason says pasteboard” rejects the cited wrong behavior |
| 🎯T99 | Regression coverage for “A Markdown to PDF test fails when the page text is missing, including when pdftotext is absent” rejects the cited wrong behavior |
| 🎯T100 | Regression coverage for “PDF import fails when the extracted words are not in the Markdown” rejects the cited wrong behavior |
| 🎯T101 | Regression coverage for “An unknown fragment kind is a per-fragment error” rejects the cited wrong behavior |
| 🎯T102 | Regression coverage for “An HTML import that names an image fails when that image is not on disk” rejects the cited wrong behavior |
| 🎯T103 | Regression coverage for “A legacy .doc file is rejected as an unrecognised binary, and the test says so” rejects the cited wrong behavior |
| 🎯T104 | Regression coverage for “The Windows gate runs the served-root refusal tests” rejects the cited wrong behavior |
| 🎯T105 | Published documentation accurately describes The per-user config and template directory is ~/.config/vellum, or $XDG_CONFIG_HOME/vellum when that variable is set. |
| 🎯T106 | Published documentation accurately describes The Windows suite runs with VELLUM_REQUIRE_DEPS=1 and 0 skips (🎯T36). |
| 🎯T107 | Published documentation accurately describes The skip census allows a skip only when its reason names "pasteboard". |
| 🎯T108 | Published documentation accurately describes Every journey except the T3 journey runs serve-view with VELLUM_T3_ADDR=off, so it never advertises to a real T3. |
| 🎯T109 | Published documentation accurately describes While serve-view runs it advertises the plugin in ~/.local/share/t3code/plugins. |
| 🎯T110 | Published documentation accurately describes Rich import writes media under ~/Library/Caches/vellum/import/…, kept 7 days or until 200 MiB. |

## Ledger verdicts

Changed existing records: 🎯T69. Stale/duplicate rows already set aside retain that verdict; achieved-in-code rows were not achieved on an unrun check.

## Source reports

- filler/audit-all-2026-11-28; mcp:launch:3527902df524b808bb7319395da55c3d47bc1f5a82504951a82b7ddb522f442a. Reports: `doc-drift-2026-11-28.md`, `ledger-2026-11-28.md`, `test-honesty-2026-11-28.md`. Copied from committed blobs without changing report bytes.

Ledger structural validation completed without errors; advisory graph warnings remain where reported. No command checks were executed.
