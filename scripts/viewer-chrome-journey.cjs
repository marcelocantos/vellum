// Viewer chrome journey: in Chrome and Firefox, against a real serve-view,
// the top bar names the file and then the document's title, the contents
// panel marks the section being read, the panel toggles (and on a narrow
// window opens over the page and closes again), the theme button shows one
// icon per mode, the mark opens the homepage, a document without headings
// has no panel, nothing overflows sideways down to phone width, and in the
// dark theme Mermaid diagrams are recoloured, each under its own SVG id.
//
// Playwright comes from editor/node_modules (`npm ci` there), with Chrome
// and Playwright’s Firefox and WebKit (npx playwright install firefox webkit).
// WebKit runs the reader journey. The diagram checks need mmdc.
const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");
const { spawn } = require("node:child_process");
const { freePort, isolatedEnv, waitForHTTP } = require("./journey-home.cjs");
const pw = require(path.join(__dirname, "..", "editor", "node_modules", "playwright"));

const title = "Chrome journey";
const filler = "Filler prose so each section is taller than a line or two. ".repeat(12);
const sections = ["Alpha", "Beta", "Gamma", "Delta", "Epsilon"];
const markdown = [
  "# " + title,
  "",
  filler,
  "",
  ...sections.flatMap((s) => [
    "## " + s,
    "",
    filler,
    "",
    "### " + s + " one",
    "",
    filler,
    "",
    "### " + s + " two",
    "",
    filler,
    "",
  ]),
  "## Diagrams",
  "",
  "```mermaid",
  "graph TD",
  "  A --> B",
  "```",
  "",
  "```mermaid",
  "pie title Share",
  '  "A" : 3',
  '  "B" : 1',
  "```",
  "",
  "## Last",
  "",
  "Short.",
  "",
].join("\n");

const failures = [];
function check(ok, message) {
  if (!ok) failures.push(message);
}

// The reader's choices follow the same sections through reload, an edit
// above them and reopening. An untouched disclosure follows the source.
async function sectionMemory(page, name, dir, origin) {
  const doc = path.join(dir, "sections.md");
  const other = path.join(dir, "another.md");
  const original = [
    "# Handbook",
    "## Install",
    "<details><summary>Notes</summary><p>Setup steps</p></details>",
    "<details><summary>Notes</summary><p>Optional tools</p></details>",
    "### Desktop",
    "<details open><summary>Warnings</summary><p>Old versions</p></details>",
    "## Build",
    "<details open><summary>Notes</summary><p>Compiler flags</p></details>",
    "### Example",
    "```text\nmake check\n```",
    "",
  ].join("\n\n");
  fs.writeFileSync(doc, original);
  fs.writeFileSync(other, original);
  const link = text => page.locator('.vellum-toc-nav a:text-is("' + text + '")');
  const twist = text => page.locator(".vellum-toc-row").filter({ has: page.getByText(text, { exact: true }) }).locator("button");
  const body = text => page.locator('details p:text-is("' + text + '")');
  const toggle = page.locator('[data-vellum="toc-toggle"]');
  const edit = page.locator('[data-vellum="edit"]');
  const folded = page.locator(".cm-line", { hasText: "```text" }).locator(".cm-foldPlaceholder");
  const restored = async why => {
    await link("Example").waitFor();
    check(!(await link("Desktop").isVisible()), name + ": contents reopened Install " + why);
    check(await body("Setup steps").isVisible(), name + ": Notes closed " + why);
    check(!(await body("Optional tools").isVisible()), name + ": sibling Notes opened " + why);
    check(!(await body("Old versions").isVisible()), name + ": Warnings reopened " + why);
  };

  await page.goto(origin + doc);
  await link("Example").waitFor();
  await twist("Install").click();
  await page.locator("summary").first().click();
  await page.getByText("Warnings", { exact: true }).press("Space");
  await edit.click();
  await page.locator(".cm-foldGutter [title='Fold line']").last().click();
  await folded.waitFor();
  await page.reload();
  await restored("after reload");
  check(await body("Compiler flags").isVisible(), name + ": second Notes lost its default");
  await edit.click();
  await folded.waitFor();
  await page.locator('[data-vellum="ed-close"]').click();

  fs.writeFileSync(doc, original
    .replace("## Install", "## Preface\n\n### Before you start\n\n## Install")
    .replace("<details open><summary>Notes", "<details><summary>Notes"));
  await link("Before you start").waitFor();
  await restored("after live reload");
  check(!(await body("Compiler flags").isVisible()), name + ": untouched Notes ignored changed default");
  await toggle.click();
  await page.goto(origin + other);
  await link("Desktop").waitFor();
  check(!(await body("Setup steps").isVisible()) && await body("Old versions").isVisible(),
    name + ": disclosure choices leaked into another document");
  await page.goto(origin + doc);
  check(!(await page.locator("#vellum-toc").isVisible()), name + ": panel reopened");
  await toggle.click();
  await restored("after reopening");
  await edit.click();
  await folded.waitFor();
  await folded.click();
  await page.reload();
  await edit.click();
  await page.locator(".cm-line", { hasText: "make check" }).waitFor();
  await page.locator('[data-vellum="ed-close"]').click();
  await page.locator('[data-vellum="toc-collapse"]').click();
  await page.reload();
  await link("Build").waitFor();
  check(!(await link("Example").isVisible()), name + ": Collapse all did not stick");
  await twist("Build").click();
  await page.reload();
  await restored("after expanding Build");
  await page.locator('[data-vellum="toc-expand"]').click();
  await page.reload();
  await link("Desktop").waitFor();

  // A branch too tall to open by default must not make its parent
  // disappear when the reader explicitly opens it and reloads.
  const tall = path.join(dir, "tall.md");
  fs.writeFileSync(tall, "# Reference\n\n## Commands\n\n" +
    Array.from({ length: 60 }, (_, i) => "### Command " + i).join("\n\n"));
  await page.goto(origin + tall);
  await link("Commands").waitFor();
  await twist("Commands").click();
  await link("Command 0").waitFor();
  await page.reload();
  await link("Command 0").waitFor();
}

// Identity of a remembered section. These are the cases a review of
// 6e2cd15 found, plus a renamed heading. Each one is ordinary in a report
// that repeats sub-headings while an agent rewrites the file.
async function foldIdentity(page, name, dir, origin) {
  await page.setViewportSize({ width: 1440, height: 900 });
  const storage = () => page.evaluate(() => {
    const source = document.querySelector(".vellum-chrome").getAttribute("data-source");
    return localStorage.getItem("vellum-sections:" + source);
  });
  const tocOpen = (text) => page.evaluate((text) => {
    const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
    return !!(a && a.getBoundingClientRect().height > 0);
  }, text);
  const waitOpen = async (texts) => {
    await page.waitForFunction((texts) => {
      const open = (text) => {
        const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
        return !!(a && a.getBoundingClientRect().height > 0);
      };
      return texts.every(open);
    }, texts, { timeout: 4000 });
  };
  const collapseNotesAbove = async (child) => {
    await page.evaluate((child) => {
      const link = [...document.querySelectorAll(".vellum-toc-nav a")].find((a) => a.textContent === child);
      const notes = link.closest(".vellum-toc-item").parentElement.closest(".vellum-toc-item");
      notes.querySelector(":scope > .vellum-toc-row button").click();
    }, child);
  };
  const report = (names) => ["# Report", ""].concat(names.flatMap((s) => [
    "## " + s, "", "### Notes", "", "#### " + s + " evidence", "", s + " body.", "",
  ])).join("\n");

  // 1. The same Notes under two parents. Collapsing Beta's and inserting
  // Gamma's above it must not move the collapse onto Gamma.
  const dup = path.join(dir, "duplicate-notes.md");
  fs.writeFileSync(dup, report(["Alpha", "Beta"]));
  await page.goto(origin + dup);
  await waitOpen(["Alpha evidence", "Beta evidence"]);
  await collapseNotesAbove("Beta evidence");
  check(!(await tocOpen("Beta evidence")) && await tocOpen("Alpha evidence"),
    name + ": Beta's Notes did not collapse");
  const storedBefore = await storage();
  fs.writeFileSync(dup, report(["Alpha", "Gamma", "Beta"]));
  await page.locator(".vellum-article h2", { hasText: /^Gamma$/ }).waitFor();
  let shifted = false;
  try {
    await page.waitForFunction(() => {
      const open = (text) => {
        const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
        return !!(a && a.getBoundingClientRect().height > 0);
      };
      return open("Alpha evidence") && open("Gamma evidence") && !open("Beta evidence");
    }, null, { timeout: 4000 });
  } catch (e) {
    shifted = true;
  }
  check(!shifted, name + ": inserting Gamma above Beta moved the collapsed Notes; before " +
    storedBefore + "; after " + (await storage()));

  // Two Notes under one parent are distinguished by a generated id today,
  // and that id counts every Notes in the document. Inserting a Notes
  // under an earlier parent must not move the collapse onto the other twin.
  const twins = path.join(dir, "twin-notes.md");
  const twinDoc = (extra) => {
    const lines = ["# Twins", "", "## Alpha", "", "### Notes", "", "#### Alpha evidence", ""];
    if (extra) lines.push("### Notes", "", "#### Alpha extra", "");
    lines.push("## Beta", "", "### Notes", "", "#### Beta first", "", "### Notes", "", "#### Beta second", "");
    return lines.join("\n");
  };
  fs.writeFileSync(twins, twinDoc(false));
  await page.goto(origin + twins);
  await waitOpen(["Beta first", "Beta second"]);
  await collapseNotesAbove("Beta second");
  check(!(await tocOpen("Beta second")) && await tocOpen("Beta first"),
    name + ": the second Notes under Beta did not collapse");
  const twinStored = await storage();
  fs.writeFileSync(twins, twinDoc(true));
  await page.locator(".vellum-article h4", { hasText: /^Alpha extra$/ }).waitFor();
  let twinsHeld = false;
  try {
    await page.waitForFunction(() => {
      const open = (text) => {
        const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
        return !!(a && a.getBoundingClientRect().height > 0);
      };
      return open("Alpha evidence") && open("Alpha extra") && open("Beta first") && !open("Beta second");
    }, null, { timeout: 4000 });
    twinsHeld = true;
  } catch (e) {
    twinsHeld = false;
  }
  check(twinsHeld, name + ": inserting a Notes earlier moved Beta's collapsed twin; before " +
    twinStored + "; after " + (await storage()));

  // A renamed heading takes the default and does not pick up a sibling's choice.
  // The child heading keeps its text; only the parent is renamed.
  const names = path.join(dir, "renamed-notes.md");
  const named = (second) => ["# Names", ""].concat(["Alpha", second].flatMap((s) => [
    "## " + s, "", "### Notes", "", "#### " + s + " evidence", "",
  ])).join("\n");
  fs.writeFileSync(names, named("Beta"));
  await page.goto(origin + names);
  await waitOpen(["Alpha evidence", "Beta evidence"]);
  await collapseNotesAbove("Alpha evidence");
  check(!(await tocOpen("Alpha evidence")), name + ": Alpha's Notes did not collapse");
  fs.writeFileSync(names, named("Beta").replace("## Alpha", "## Later"));
  await page.locator(".vellum-article h2", { hasText: /^Later$/ }).waitFor();
  let renamedOk = false;
  try {
    await page.waitForFunction(() => {
      const open = (text) => {
        const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
        return !!(a && a.getBoundingClientRect().height > 0);
      };
      // The renamed parent's child is still "Alpha evidence". It must open.
      return open("Alpha evidence") && open("Beta evidence");
    }, null, { timeout: 4000 });
    renamedOk = true;
  } catch (e) {
    renamedOk = false;
  }
  check(renamedOk, name + ": a renamed heading kept a choice or took a sibling's; storage " + (await storage()));

  // 2. Two fences that open the same way. Folding the second must not
  // come back as the first folded.
  const fences = path.join(dir, "same-fences.md");
  fs.writeFileSync(fences, ["# Folds", "", "## Work", "", "```text", "same line", "alpha", "```", "", "```text", "same line", "beta", "```", ""].join("\n"));
  await page.goto(origin + fences);
  await page.locator(".vellum-article h2", { hasText: "Work" }).waitFor();
  await page.locator('[data-vellum="edit"]').click();
  await page.locator(".cm-editor").waitFor();
  // .cm-editor appears before CodeMirror draws the fold gutter. Under load
  // that gap is long enough that an immediate query reports "no gutter cell".
  // Wait for the second fence's fold marker; a missing marker still fails.
  const foldMarkerOnSecondFence = () => {
    const lines = [...document.querySelectorAll(".cm-content .cm-line")];
    const opens = lines.filter((l) => l.textContent.startsWith("```text"));
    const line = opens[1];
    if (!line) return false;
    const gutter = [...document.querySelectorAll(".cm-foldGutter .cm-gutterElement")];
    const rect = line.getBoundingClientRect();
    const cell = gutter.find((g) => {
      const r = g.getBoundingClientRect();
      return r.bottom > rect.top + 1 && r.top < rect.bottom - 1;
    });
    return !!(cell && cell.querySelector("[title='Fold line']"));
  };
  try {
    await page.waitForFunction(foldMarkerOnSecondFence, null, { timeout: 20000 });
  } catch (e) {
    // Fall through: the click path names why the marker is missing.
  }
  const clicked = await page.evaluate(() => {
    const lines = [...document.querySelectorAll(".cm-content .cm-line")];
    const opens = lines.filter((l) => l.textContent.startsWith("```text"));
    const line = opens[1];
    if (!line) return "openers " + opens.length;
    const gutter = [...document.querySelectorAll(".cm-foldGutter .cm-gutterElement")];
    const rect = line.getBoundingClientRect();
    const cell = gutter.find((g) => {
      const r = g.getBoundingClientRect();
      return r.bottom > rect.top + 1 && r.top < rect.bottom - 1;
    });
    if (!cell) return "no gutter cell";
    const marker = cell.querySelector("[title='Fold line']");
    if (!marker) return "titles " + [...cell.querySelectorAll("[title]")].map((e) => e.getAttribute("title")).join(",");
    marker.click();
    return "ok";
  });
  check(clicked === "ok", name + ": could not fold the second fence (" + clicked + ")");
  if (clicked === "ok") {
    await page.reload();
    await page.locator('[data-vellum="edit"]').click();
    await page.locator(".cm-editor").waitFor();
    let foldedSecond = false;
    let seen = "";
    try {
      await page.waitForFunction(() => {
        const lines = [...document.querySelectorAll(".cm-content .cm-line")].map((l) => l.textContent);
        return lines.includes("alpha") && !lines.includes("beta");
      }, null, { timeout: 4000 });
      foldedSecond = true;
    } catch (e) {
      seen = await page.evaluate(() => [...document.querySelectorAll(".cm-content .cm-line")].map((l) => l.textContent).join(" | "));
    }
    check(foldedSecond, name + ": folding the second fence restored the first; lines " + seen);
    await page.locator('[data-vellum="ed-close"]').click();
  }

  // 3. Two Notes disclosures. Editing a paragraph inside the open one
  // must not close it.
  const discs = path.join(dir, "duplicate-details.md");
  const disc = (second) => ["# Handbook", "", "## Alpha", "",
    "<details><summary>Notes</summary><p>First body</p></details>", "",
    "<details><summary>Notes</summary><p>" + second + "</p></details>", ""].join("\n");
  fs.writeFileSync(discs, disc("Second body"));
  await page.goto(origin + discs);
  await page.locator("summary").nth(1).waitFor();
  await page.locator("summary").nth(1).click();
  await page.locator("details p", { hasText: "Second body" }).waitFor();
  fs.writeFileSync(discs, disc("Second body edited"));
  await page.waitForFunction(() => document.querySelector(".vellum-article").textContent.includes("Second body edited"));
  check(await page.locator("details p", { hasText: "Second body edited" }).isVisible(),
    name + ": editing inside an open Notes closed it");
  check(!(await page.locator("details p", { hasText: "First body" }).isVisible()),
    name + ": the other Notes opened when its sibling was edited");

  // A heading that is missing for one view keeps its choice, so a file
  // rewritten in two steps does not lose it. Missing on the next view too,
  // the choice is dropped.
  const prune = path.join(dir, "prune-sections.md");
  const pruned = (stay, gone) => ["# Prune", "", "## Stay", "", stay, "", "### Stay child", ""].concat(gone ? ["## Gone", "", "### Gone child", ""] : []).join("\n");
  fs.writeFileSync(prune, pruned("one", true));
  await page.goto(origin + prune);
  await waitOpen(["Stay child", "Gone child"]);
  await page.evaluate(() => {
    const link = [...document.querySelectorAll(".vellum-toc-nav a")].find((a) => a.textContent === "Gone child");
    const item = link.closest(".vellum-toc-item").parentElement.closest(".vellum-toc-item");
    item.querySelector(":scope > .vellum-toc-row button").click();
  });
  check(!(await tocOpen("Gone child")), name + ": Gone did not collapse");
  fs.writeFileSync(prune, pruned("two", false));
  await page.waitForFunction(() => document.querySelector(".vellum-article").textContent.includes("\ntwo") || document.querySelector(".vellum-article").innerText.includes("two"));
  const afterOneMiss = await storage();
  check(afterOneMiss && afterOneMiss.includes("Gone"), name + ": a heading missing for one view lost its choice; storage " + afterOneMiss);
  fs.writeFileSync(prune, pruned("three", true));
  await page.waitForFunction(() => document.querySelector(".vellum-article").textContent.includes("three"));
  let cameBack = false;
  try {
    await page.waitForFunction(() => {
      const open = (text) => {
        const a = [...document.querySelectorAll(".vellum-toc-nav a")].find((n) => n.textContent === text);
        return !!(a && a.getBoundingClientRect().height > 0);
      };
      return open("Stay child") && !open("Gone child");
    }, null, { timeout: 4000 });
    cameBack = true;
  } catch (e) {
    cameBack = false;
  }
  check(cameBack, name + ": a heading removed and put back in two steps lost its collapse; storage " + (await storage()));
  fs.writeFileSync(prune, pruned("four", false));
  await page.waitForFunction(() => document.querySelector(".vellum-article").textContent.includes("four"));
  fs.writeFileSync(prune, pruned("five", false));
  await page.waitForFunction(() => document.querySelector(".vellum-article").textContent.includes("five"));
  const afterTwoMisses = await storage();
  check(!afterTwoMisses || !afterTwoMisses.includes("Gone"),
    name + ": a heading gone for two views left its choice stored; storage " + afterTwoMisses);
}

// The reader moves only when they ask. History entries remember the
// passage, an automatic re-render keeps it on screen, and a browser
// reload with a hash goes to that hash. Offsets are pixels of the
// element crossing the top of the pane.
async function readerPlace(page, name, dir, origin) {
  await page.setViewportSize({ width: 1440, height: 900 });
  const filler = "Filler prose so the section is taller than the pane. ".repeat(3);
  const tail = "Tail prose so this passage can sit above the fold. ".repeat(40);
  const held = (id) => Array.from({ length: 24 }, (_, i) =>
    id + "-held-passage line " + i + " stays on screen while the reader moves.").join(" ");
  const section = (name, body) => ["## " + name, "", filler, "", body, "", tail, ""].join("\n");
  const docOf = (gammaExtra) => [
    "# Place",
    "",
    "Jump to [Beta](#beta), [Gamma](#gamma) and [Delta](#delta).",
    "",
    "## Alpha",
    "",
    "<details><summary>Extra above</summary>",
    "Hidden bulk. ".repeat(40),
    "</details>",
    "",
    filler,
    "",
    section("Beta", held("beta")),
    section("Gamma", [gammaExtra, held("gamma")].filter(Boolean).join("\n\n")),
    section("Delta", held("delta")),
  ].join("\n");
  const file = path.join(dir, `place-${name}.md`);
  fs.writeFileSync(file, docOf(""));
  // Force the viewer to compensate for reflow itself, including after reloads.
  await page.addInitScript(() => {
    document.addEventListener("DOMContentLoaded", () => {
      const pane = document.getElementById("vellum-scroll");
      if (pane) pane.style.overflowAnchor = "none";
    });
  });
  const pane = page.locator("#vellum-scroll");
  const paint = () => page.evaluate(() => new Promise(resolve => {
    requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(() => resolve())));
  }));
  const offset = (selector, marker) => page.locator(".vellum-article " + selector, { hasText: marker }).first()
    .evaluate(el => el.getBoundingClientRect().top - document.getElementById("vellum-scroll").getBoundingClientRect().top);
  const expectPlace = async (marker, y, why, selector = "p", hash) => {
    await paint();
    const actual = await offset(selector, marker);
    const fragment = new URL(page.url()).hash;
    check(Math.abs(actual - y) <= 3 && (hash === undefined || fragment === hash),
      name + ": " + why + " put " + marker + " at " + actual + "px " + fragment + ", wanted " + y + "px " + (hash || ""));
  };
  const park = async (marker, y, selector = "p") => {
    const delta = await offset(selector, marker) - y;
    await pane.evaluate((el, delta) => { el.scrollTop += delta; }, delta);
    await expectPlace(marker, y, "setup", selector);
  };
  const follow = async label => {
    await page.locator(".vellum-article a", { hasText: label }).evaluate(a => a.click());
    await expectPlace(label, 4, "link", "h2", "#" + label.toLowerCase());
  };
  const go = async dir => {
    if (dir === "back") await page.goBack({ timeout: 5000 });
    else await page.goForward({ timeout: 5000 });
  };
  const revised = async token => {
    await page.waitForFunction(text => document.querySelector(".vellum-article")?.textContent.includes(text),
      token, { polling: 25, timeout: 10000 });
  };
  // A non-atomic save can be rendered between truncate and write. Force
  // that intermediate page to paint before completing the same save.
  const truncated = path.join(dir, "truncated-" + name + ".md");
  fs.writeFileSync(truncated, docOf(""));
  await page.goto(origin + truncated);
  await paint();
  await follow("Gamma");
  await park("gamma-held", -80);
  fs.truncateSync(truncated);
  await page.waitForFunction(() => document.querySelector(".vellum-article")?.textContent.trim() === "");
  await paint();
  fs.writeFileSync(truncated, docOf("Content after truncation.\n\n" + filler));
  await revised("Content after truncation.");
  await expectPlace("gamma-held", -80, "truncate then write", "p", "#gamma");

  // A writer that saves in pieces shows the page shortened documents. The
  // reader's place waits for the rest of the file.
  const whole = docOf("");
  const gammaHeld = held("gamma");
  const prefix = (cut, n) => whole.slice(0, cut) + "\n\nPiece " + n + ".";
  const partial = path.join(dir, "partial-" + name + ".md");
  // Leave the old page before rewriting, or its own reload races the visit.
  const visit = async text => {
    await page.goto("about:blank");
    fs.writeFileSync(partial, text);
    await page.goto(origin + partial);
    await paint();
    await follow("Gamma");
  };
  const openPartial = async () => {
    await visit(whole);
    await park("gamma-held", -80);
  };
  const save = async (text, token) => {
    fs.writeFileSync(partial, text);
    await revised(token);
    await paint();
  };
  const finish = token => save(whole + "\n\n" + token, token);
  await openPartial();
  // Without the passage, with half of it, and with nothing after it.
  await save(prefix(whole.indexOf("## Gamma"), 1), "Piece 1.");
  await save(prefix(whole.indexOf("gamma-held-passage line 2 "), 2), "Piece 2.");
  await save(prefix(whole.indexOf(gammaHeld) + gammaHeld.length, 3), "Piece 3.");
  await finish("Whole again.");
  await expectPlace("gamma-held", -80, "partial saves", "p", "#gamma");

  // An earlier copy of the passage is not the reader's passage.
  const echoed = whole.replace("## Beta", gammaHeld + "\n\n## Beta");
  await visit(echoed);
  const last = page.locator(".vellum-article p", { hasText: "gamma-held" }).last();
  const lastOffset = () => last.evaluate(el => el.getBoundingClientRect().top -
    document.getElementById("vellum-scroll").getBoundingClientRect().top);
  await pane.evaluate((el, delta) => { el.scrollTop += delta; }, await lastOffset() + 80);
  await paint();
  await save(echoed.slice(0, echoed.indexOf("## Gamma")) + "\n\nPiece 4.", "Piece 4.");
  await save(echoed + "\n\nEcho whole.", "Echo whole.");
  check(Math.abs(await lastOffset() + 80) <= 3, name + ": a repeated passage took the place, left at " + await lastOffset() + "px");

  // A reader who scrolls the shortened page has chosen a new place.
  await openPartial();
  await save(prefix(whole.indexOf("## Gamma"), 5), "Piece 5.");
  await park("beta-held", -40);
  await finish("Whole after scrolling.");
  await expectPlace("beta-held", -40, "scroll during a partial save");

  // The wait ends: a late rest of the file leaves the reader where they are.
  await openPartial();
  await save(prefix(whole.indexOf("## Gamma"), 6), "Piece 6.");
  const left = await pane.evaluate(el => el.scrollTop);
  await page.evaluate(() => { const now = Date.now; Date.now = () => now() + 31000; });
  await finish("Whole too late.");
  const now = await pane.evaluate(el => el.scrollTop);
  check(Math.abs(now - left) <= 3, name + ": an expired place moved the reader from " + left + " to " + now);

  // A diagram that is still loading leaves the page too short for a moment.
  const tall = last => ["# Late", "", tail, "", held("late"), "", "```mermaid", "graph TD",
    "  " + Array.from({ length: 14 }, (_, i) => "n" + i).join(" --> ") + " --> " + last, "```", ""].join("\n");
  const drawn = () => page.locator(".vellum-article .mermaid-svg svg").waitFor({ timeout: 60000 });
  const late = path.join(dir, "late-" + name + ".md");
  fs.writeFileSync(late, tall("first"));
  await page.goto(origin + late);
  await drawn();
  await paint();
  await park("late-held", 20);
  const slow = async route => {
    await new Promise(resolve => setTimeout(resolve, 500));
    await route.continue();
  };
  await page.route("**/fragment?**", slow);
  fs.writeFileSync(late, tall("second") + "\nLate revision.");
  await revised("Late revision.");
  await drawn();
  await expectPlace("late-held", 20, "a diagram that loads late");
  await page.unroute("**/fragment?**", slow);

  // Every revision must reach the screen. Alternating a paragraph above
  // the reader exposes fractional errors that compound on each round trip.
  const alternating = path.join(dir, "alternating-" + name + ".md");
  fs.writeFileSync(alternating, docOf(""));
  await page.goto(origin + alternating);
  await paint();
  await follow("Gamma");
  await park("gamma-held", -91);
  const start = await offset("p", "gamma-held");
  let worst = 0;
  let finalOffset = start;
  for (let revision = 1; revision <= 60; revision++) {
    const token = "Alternating revision " + revision + ".";
    fs.writeFileSync(alternating, docOf(revision % 2 ? "An extra line above the passage." : "") + "\n\n" + token);
    await revised(token);
    await paint();
    finalOffset = await offset("p", "gamma-held");
    worst = Math.max(worst, Math.abs(finalOffset - start));
    check(new URL(page.url()).hash === "#gamma", name + ": lost #gamma at " + token);
  }
  console.log(name + ": 60 alternating rewrites, start " + start + "px, end " + finalOffset + "px, maximum drift " + worst + "px");
  check(worst <= 1, name + ": alternating rewrites moved the passage by " + worst + "px");

  // Two insertions followed by a removal need not cancel when every
  // restored position is rounded independently.
  for (let revision = 1; revision <= 9; revision++) {
    const token = "Three heights " + revision + ".";
    const extra = "An extra line above the passage.\n\n".repeat(revision % 3);
    fs.writeFileSync(alternating, docOf(extra) + "\n\n" + token);
    await revised(token);
    await paint();
    const drift = Math.abs(await offset("p", "gamma-held") - start);
    check(drift <= 1, name + ": " + token + " drifted " + drift + "px");
  }

  if (process.env.VELLUM_JOURNEY_ONLY === "drift") return;

  await page.goto(origin + file);
  await paint();
  check(await pane.evaluate(el => !CSS.supports("overflow-anchor", "none") || getComputedStyle(el).overflowAnchor === "none"),
    name + ": browser anchoring is still enabled");
  await follow("Beta");
  await pane.evaluate(el => { el.scrollTop += 350; });
  await paint();
  await pane.evaluate(el => { el.scrollTop -= 350; });
  await expectPlace("Beta", 4, "scroll straight back", "h2");
  await park("beta-held", -30);
  await follow("Gamma");
  await park("gamma-held", -110);
  await follow("Delta");
  await park("delta-held", -60);
  await go("back");
  await go("forward");
  await expectPlace("delta-held", -60, "immediate forward", "p", "#delta");
  await go("back");
  await expectPlace("gamma-held", -110, "back", "p", "#gamma");
  await go("back");
  await expectPlace("beta-held", -30, "back", "p", "#beta");
  await go("forward");
  await expectPlace("gamma-held", -110, "forward", "p", "#gamma");

  await page.locator('[data-vellum="edit"]').click();
  await page.locator(".cm-editor").waitFor({ timeout: 20000 });
  await page.locator('[data-vellum="ed-close"]').click();
  await page.locator(".vellum-article").waitFor();
  await expectPlace("gamma-held", -110, "closing editor");

  for (const toggle of ["hiding", "showing"]) {
    await page.locator('[data-vellum="toc-toggle"]').click();
    await expectPlace("gamma-held", -110, toggle + " the contents");
  }
  // The first line stays visible while the prose above it reflows.
  await park("gamma-held", -5);
  const height = () => pane.evaluate(el => el.scrollHeight);
  const wide = await height();
  await page.setViewportSize({ width: 520, height: 900 });
  await expectPlace("gamma-held", -5, "narrowing to 520px");
  check(await height() > wide, name + ": narrow window did not reflow the document");
  await page.setViewportSize({ width: 1440, height: 900 });
  await expectPlace("gamma-held", -5, "widening");
  await park("gamma-held", -20);
  const before = await height();
  await page.evaluate(async () => {
    const image = document.createElement("img");
    document.querySelector(".vellum-article").prepend(image);
    image.src = "data:image/svg+xml," + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="80" height="480"/>');
    await image.decode();
  });
  await expectPlace("gamma-held", -20, "loading an image above");
  check(await height() > before, name + ": image did not change layout");
  await park("gamma-held", -40);
  const closed = await height();
  const fold = page.locator(".vellum-article details").first();
  await fold.evaluate(el => { el.open = true; });
  await expectPlace("gamma-held", -40, "opening a fold above");
  check(await height() > closed, name + ": fold did not expand");
  await fold.evaluate(el => { el.open = false; });
  await expectPlace("gamma-held", -40, "closing a fold above");

  await park("gamma-held", -110);
  const inserted = "INSERTED BLOCK ABOVE THE READER. ".repeat(40);
  fs.writeFileSync(file, docOf(inserted));
  await revised("INSERTED BLOCK ABOVE THE READER.");
  await expectPlace("gamma-held", -110, "insertion", "p", "#gamma");
  fs.rmSync(file);
  fs.writeFileSync(file, docOf("RECREATED MARKER.\n\n" + inserted));
  await revised("RECREATED MARKER.");
  await expectPlace("gamma-held", -110, "recreation", "p", "#gamma");
  await page.reload();
  await expectPlace("Gamma", 4, "manual reload", "h2", "#gamma");

  await park("gamma-held", -75);
  const other = path.join(dir, "other-" + name + ".md");
  fs.writeFileSync(other, "# Elsewhere\n");
  await page.goto(origin + other);
  await revised("Elsewhere");
  check(await page.evaluate(() => !Object.keys(sessionStorage).some(key => key.startsWith("vellum-scroll:"))),
    name + ": leaving the file left a per-file scroll record behind");
  await page.goBack();
  await revised("RECREATED MARKER.");
  await expectPlace("gamma-held", -75, "back from another file", "p", "#gamma");

  const marker = "Copper kestrels nest below the ridge overlooking the eastern valley.";
  const bulk = filler.repeat(7);
  const end = "\n\n## Delta\n\n" + tail.repeat(3);
  const parent = "# Tree\n\n" + bulk + "\n\n## Gamma\n\n" + bulk + "\n\n";
  const sub = parent + "### Sub\n\n" + marker;
  const table = bulk + "\n\n| Note |\n| --- |\n";
  const row = "| " + marker + " " + filler + " |\n";
  for (const [kind, original, updated, target, selector] of [
    ["drop", sub, parent, "Gamma", "h2"],
    ["rename", sub, parent + "### Changed\n\nReplacement", "Gamma", "h2"],
    ["rename-parent", sub, sub.replace("## Gamma", "## Changed")],
    ["move", sub, parent + "### Sub\n\nElsewhere\n\n## Other\n\n" + marker],
    ["preamble", bulk + "\n\n" + marker, bulk.repeat(2) + "\n\n" + marker],
    ["bare", bulk + "\n\n" + marker, bulk.repeat(2) + "\n\n" + marker],
    // Change both neighbours. Anchoring to either one would move this cell.
    ["cell", table + row, table + "| New row above |\n" + row + "| New row below |", marker, "td"],
  ]) {
    const sample = path.join(dir, kind + "-" + name + ".md");
    const suffix = kind === "bare" ? "\n\n" + tail.repeat(3) : end;
    fs.writeFileSync(sample, original + suffix);
    await page.goto(origin + sample);
    await paint();
    await park(marker, -3, selector === "td" ? "td" : "p");
    fs.writeFileSync(sample, updated + suffix + "\n\nUpdated " + kind + ".");
    await revised("Updated " + kind + ".");
    await expectPlace(target || marker, selector === "h2" ? 4 : -3, kind, selector || "p");
  }

  // Seed storage before the viewer reads it. A pagehide save would
  // overwrite a bad value written immediately before a reload.
  await page.goto(origin + file);
  await paint();
  await park("gamma-held", -75);
  await page.reload();
  await expectPlace("gamma-held", -75, "manual reload without a fragment", "p", "");
  await page.waitForFunction(() => history.state?.place?.key && history.state.place.y === document.getElementById("vellum-scroll").scrollTop);
  const saved = await page.evaluate(() => history.state.place);
  const source = await page.locator(".vellum-chrome").getAttribute("data-source");
  let number = 0;
  for (const bad of [saved, null, false, 1, "text", [], {}, ...[1, {}, [], true, null].map(quote => ({ ...saved, quote })),
    { ...saved, offset: "5" }, { ...saved, base: ["toc", [false]] }, { ...saved, focus: { id: 1 } }]) {
    const sample = path.join(dir, "bad-" + number++ + "-" + name + ".md");
    fs.writeFileSync(sample, docOf(""));
    const key = "vellum-scroll:" + path.join(path.dirname(source), path.basename(sample));
    await page.evaluate(({ key, bad }) => sessionStorage.setItem(key, JSON.stringify(bad)), { key, bad });
    await page.goto(origin + sample);
    await paint();
    if (bad === saved) await expectPlace("gamma-held", -75, "valid storage control");
    else check(await pane.evaluate(el => el.scrollTop === 0), name + ": restored invalid place " + JSON.stringify(bad));
  }

  // Force one watch notification before the first paint of the updated
  // document. Real bursts below exercise the same race without intervention.
  const race = path.join(dir, "unpainted-" + name + ".md");
  fs.writeFileSync(race, docOf(""));
  await page.goto(origin + race);
  await paint();
  await follow("Gamma");
  await park("gamma-held", -80);
  await page.addInitScript(() => {
    if (sessionStorage.getItem("delay-first-paint")) {
      sessionStorage.removeItem("delay-first-paint");
      window.requestAnimationFrame = () => 0;
    }
  });
  await page.evaluate(() => sessionStorage.setItem("delay-first-paint", "yes"));
  fs.writeFileSync(race, docOf("Unpainted version."));
  await revised("Unpainted version.");
  fs.writeFileSync(race, docOf("Final revision after queued rewrite."));
  await revised("Final revision after queued rewrite.");
  await expectPlace("gamma-held", -80, "rewrite before first paint", "p", "#gamma");

  // The intervals drive writes, never decide whether a reload has completed.
  // Each burst starts on a fresh hashed passage, independent of the last one.
  for (const gap of [5, 25, 75, 120, 200]) {
    const burst = path.join(dir, "burst-" + gap + "-" + name + ".md");
    fs.writeFileSync(burst, docOf(""));
    await page.goto(origin + burst);
    await paint();
    await follow("Gamma");
    await park("gamma-held", -80);
    for (let i = 0; i < 50; i++) {
      if (i) await new Promise(resolve => setTimeout(resolve, gap));
      fs.writeFileSync(burst, docOf("Revision " + gap + "-" + i + ".\n\n" + filler));
    }
    await revised("Revision " + gap + "-49.");
    await expectPlace("gamma-held", -80, gap + "ms burst", "p", "#gamma");
  }
}

(async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "vellum-chrome-journey-"));
  const doc = path.join(dir, "journey.md");
  const plain = path.join(dir, "plain.md");
  fs.writeFileSync(doc, markdown);
  fs.writeFileSync(plain, "Just a paragraph.\n\nAnd another.\n");
  const port = await freePort();
  const origin = "http://127.0.0.1:" + port;
  const server = spawn(process.env.VELLUM_BINARY || "./vellum", ["serve-view", "--addr", "127.0.0.1:" + port], { stdio: "inherit", env: isolatedEnv({ HOME: path.join(dir, "home") }) });
  try {
    // All three engines share this listener. Wait for a real HTTP response
    // before racing the first navigation against server startup.
    await waitForHTTP(origin, server);
    const readers = [["chromium", { channel: "chrome" }], ["firefox", {}], ["webkit", {}]]
      .filter(([n]) => !process.env.VELLUM_JOURNEY_BROWSER || process.env.VELLUM_JOURNEY_BROWSER === n);
    if (process.env.VELLUM_JOURNEY_ONLY !== "identity") {
      if (!readers.length) throw Error("Unknown journey browser");
      const results = await Promise.allSettled(readers.map(async ([name, opts]) => {
        const browser = await pw[name].launch({ headless: true, ...opts });
        try {
          const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
          page.on("pageerror", e => failures.push(name + ": page error " + e.message));
          await readerPlace(page, name, dir, origin);
          console.log(name + ": reader journey finished");
        } finally {
          await browser.close();
        }
      }));
      for (const result of results) {
        if (result.status === "rejected") failures.push(result.reason.stack);
      }
    }
    for (const [name, opts] of readers) {
      if (name === "webkit" || ["place", "drift"].includes(process.env.VELLUM_JOURNEY_ONLY)) continue;
      const browser = await pw[name].launch({ headless: true, ...opts });
      try {
        const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
        page.on("pageerror", (e) => failures.push(`${name}: page error ${e.message}`));
        await page.goto(origin + doc);
        if (process.env.VELLUM_JOURNEY_ONLY === "identity") {
          await foldIdentity(page, name, dir, origin);
          continue;
        }
        await page.waitForSelector(".vellum-toc-nav a");
        // The contents panel fills itself a level at a time.
        await page.waitForTimeout(800);
        const pane = page.locator("#vellum-scroll");
        const titled = () => page.locator(".vellum-doc").evaluate((e) => e.classList.contains("is-titled"));
        // Wait on the state itself; the check after it reports a state that never comes.
        const settled = (fn, arg) => page.waitForFunction(fn, arg, { timeout: 30000 }).catch(() => {});
        // A jump scrolls smoothly: it is over once the pane has held still for a dozen frames.
        const stillScrolling = () =>
          page
            .waitForFunction(
              () => {
                const t = document.getElementById("vellum-scroll").scrollTop;
                const w = window;
                if (w.__journeyStill && w.__journeyStill.t === t) w.__journeyStill.n++;
                else w.__journeyStill = { t, n: 0 };
                return w.__journeyStill.n >= 12;
              },
              null,
              { timeout: 30000, polling: "raf" },
            )
            .catch(() => {});
        const scrollTo = (heading) =>
          page.evaluate((text) => {
            const h = [...document.querySelectorAll(".vellum-article :is(h2, h3)")].find((e) => e.textContent.trim() === text);
            const pane = document.getElementById("vellum-scroll");
            pane.scrollTop += h.getBoundingClientRect().top - pane.getBoundingClientRect().top - 4;
          }, heading);

        // The bar: file name, then the title once the h1 is gone; a click
        // on it returns to the top.
        check((await page.locator(".vellum-docname").innerText()) === "journey.md", `${name}: bar does not name the file`);
        check(!(await titled()), `${name}: bar shows the title before any scroll`);
        await scrollTo("Beta");
        await settled(() => document.querySelector(".vellum-doc").classList.contains("is-titled"));
        check(await titled(), `${name}: bar does not show the title after scrolling`);
        check((await page.locator(".vellum-doctitle").innerText()) === title, `${name}: bar title text is wrong`);
        await page.click(".vellum-doc");
        await stillScrolling();
        await settled(() => document.getElementById("vellum-scroll").scrollTop === 0 && !document.querySelector(".vellum-doc").classList.contains("is-titled"));
        check((await pane.evaluate((e) => e.scrollTop)) === 0, `${name}: a click on the bar label does not return to the top`);
        check(!(await titled()), `${name}: bar still shows the title at the top`);

        const where = (heading) =>
          page.evaluate((text) => {
            const h = [...document.querySelectorAll(".vellum-article :is(h2, h3)")].find((e) => e.textContent.trim() === text);
            const pane = document.getElementById("vellum-scroll");
            const top = h.getBoundingClientRect().top - pane.getBoundingClientRect().top;
            return `the heading is ${top}px below the pane's top, scroll ${pane.scrollTop} of ${pane.scrollHeight - pane.clientHeight}`;
          }, heading);

        // The contents panel marks the section at the top of the pane and
        // keeps its link in view.
        for (const heading of ["Alpha one", "Gamma", "Delta two", "Epsilon"]) {
          await scrollTo(heading);
          await settled((h) => {
            const links = [...document.querySelectorAll(".vellum-toc-active")];
            return links.length === 1 && [h, h.split(" ")[0]].includes(links[0].textContent);
          }, heading);
          const active = await page.evaluate(() => {
            const links = [...document.querySelectorAll(".vellum-toc-active")];
            const toc = document.getElementById("vellum-toc").getBoundingClientRect();
            return links.map((a) => {
              const r = a.getBoundingClientRect();
              return { text: a.textContent, shown: r.height > 0 && r.top >= toc.top && r.bottom <= toc.bottom };
            });
          });
          check(active.length === 1, `${name}: at "${heading}" ${active.length} links are marked`);
          // A link inside a collapsed section is stood in for by its section's.
          const want = [heading, heading.split(" ")[0]];
          check(active[0] && want.includes(active[0].text), `${name}: at "${heading}" the panel marks ${JSON.stringify(active)}; ${await where(heading)}`);
          check(active[0] && active[0].shown, `${name}: the marked link for "${heading}" is out of view`);
        }
        // A click marks its section and brings the heading just under the bar.
        await page.click('.vellum-toc-nav a:text-is("Beta")');
        // The jump is over when the heading sits just under the bar and the pane holds still there.
        await settled(() => {
          const h = [...document.querySelectorAll(".vellum-article h2")].find((e) => e.textContent.trim() === "Beta");
          const under = h.getBoundingClientRect().top - document.getElementById("vellum-scroll").getBoundingClientRect().top;
          return under >= 0 && under < 40 && [...document.querySelectorAll(".vellum-toc-active")].some((a) => a.textContent.trim() === "Beta");
        });
        await stillScrolling();
        check((await page.locator(".vellum-toc-active").innerText()) === "Beta", `${name}: a clicked link is not the marked one`);
        const under = await page.evaluate(() => {
          const h = [...document.querySelectorAll(".vellum-article h2")].find((e) => e.textContent.trim() === "Beta");
          return h.getBoundingClientRect().top - document.getElementById("vellum-scroll").getBoundingClientRect().top;
        });
        check(under >= 0 && under < 40, `${name}: the jumped-to heading is ${under}px below the bar`);
        // The end of the document marks its last section, which is too
        // short to reach the top of the pane.
        // A click holds the marked section for a fixed time (ACTIVE_HEADING_HOLD_MS in
        // the viewer), by the wall clock, so that is the one wait that is not a load guess:
        // scroll once it has passed, for the pane marks nothing while it holds.
        await page.waitForFunction(() => document.querySelector(".vellum-toc-active"), null, { timeout: 30000 }).catch(() => {});
        await page.waitForTimeout(1200);
        await pane.evaluate((e) => (e.scrollTop = e.scrollHeight));
        await stillScrolling();
        await settled(() => [...document.querySelectorAll(".vellum-toc-active")].some((a) => a.textContent.trim() === "Last"));
        check((await page.locator(".vellum-toc-active").innerText()) === "Last", `${name}: the end of the document does not mark the last section: ${JSON.stringify(await page.evaluate(() => [...document.querySelectorAll(".vellum-toc-active")].map((a) => a.textContent)))}`);

        // The panel's toggle.
        const toggle = page.locator('[data-vellum="toc-toggle"]');
        await toggle.click();
        check(!(await page.locator("#vellum-toc").isVisible()), `${name}: the toggle does not hide the panel`);
        check((await toggle.getAttribute("title")) === "Show contents", `${name}: the toggle's label did not change`);
        await toggle.click();
        check(await page.locator("#vellum-toc").isVisible(), `${name}: the toggle does not show the panel`);

        // The theme button shows exactly one icon in each of its modes.
        const modes = new Set();
        for (let i = 0; i < 3; i++) {
          await page.click('[data-vellum="theme"]');
          const state = await page.evaluate(() => ({
            mode: document.documentElement.dataset.vellumTheme,
            shown: [...document.querySelectorAll(".vellum-theme-btn svg")].filter((s) => getComputedStyle(s).display !== "none").length,
          }));
          modes.add(state.mode);
          check(state.shown === 1, `${name}: theme ${state.mode} shows ${state.shown} icons`);
        }
        check(modes.size === 3, `${name}: the theme button visits ${[...modes]}`);

        // Dark theme: diagrams lose their white ground and are recoloured;
        // each has its own SVG id, so one's styles do not reach another.
        await page.evaluate(() => {
          document.documentElement.dataset.vellumTheme = "dark";
          [...document.querySelectorAll(".vellum-article h2")].find((e) => e.textContent.trim() === "Diagrams").scrollIntoView();
        });
        await page.waitForFunction(() => document.querySelectorAll(".vellum-article .mermaid-svg svg").length === 2, null, { timeout: 60000 });
        const diagrams = (theme) =>
          page.evaluate((theme) => {
            document.documentElement.dataset.vellumTheme = theme;
            return [...document.querySelectorAll(".vellum-article .mermaid-svg > svg")].map((s) => {
              const cs = getComputedStyle(s);
              return { id: s.id, filter: cs.filter, ground: cs.backgroundColor };
            });
          }, theme);
        const dark = await diagrams("dark");
        check(new Set(dark.map((d) => d.id)).size === 2 && dark.every((d) => /^mmd-[0-9a-f]{12}$/.test(d.id)), `${name}: diagram ids are ${dark.map((d) => d.id)}`);
        check(dark.every((d) => d.filter.includes("invert")), `${name}: dark diagrams are not recoloured: ${dark.map((d) => d.filter)}`);
        check(dark.every((d) => d.ground === "rgba(0, 0, 0, 0)"), `${name}: dark diagrams keep a ground: ${dark.map((d) => d.ground)}`);
        const light = await diagrams("light");
        check(light.every((d) => d.filter === "none"), `${name}: light diagrams are filtered: ${light.map((d) => d.filter)}`);

        // The message after an action goes away when clicked.
        await page.evaluate(() => {
          const s = document.getElementById("vellum-status");
          s.textContent = "Something failed";
          s.hidden = false;
        });
        await page.click("#vellum-status");
        check(!(await page.locator("#vellum-status").isVisible()), `${name}: the status message does not dismiss on click`);

        // The mark opens the homepage, which lists the document.
        await page.click(".vellum-home");
        await page.waitForSelector("#recent");
        check(new URL(page.url()).pathname === "/", `${name}: the mark opened ${page.url()}`);
        await page.click(`#recent a:has-text("${title}")`);
        await page.waitForSelector(".vellum-article h1");
        check(decodeURI(new URL(page.url()).pathname).endsWith("journey.md"), `${name}: the homepage row opened ${page.url()}`);

        // A narrow window: the panel opens over the page, and a click
        // outside, Escape, or a link closes it. Nothing overflows sideways.
        const overflow = () =>
          page.evaluate(() => {
            const bar = document.querySelector(".vellum-toolbar");
            const pane = document.getElementById("vellum-scroll");
            return { bar: bar.scrollWidth - bar.clientWidth, page: document.documentElement.scrollWidth - innerWidth, pane: pane.scrollWidth - pane.clientWidth };
          });
        await page.setViewportSize({ width: 600, height: 800 });
        await page.waitForTimeout(200);
        const tocShown = () => page.locator("#vellum-toc").isVisible();
        check(!(await tocShown()), `${name}: the panel is open on a narrow window`);
        await toggle.click();
        check(await tocShown(), `${name}: narrow toggle does not open the panel`);
        await page.mouse.click(560, 400);
        check(!(await tocShown()), `${name}: a click outside does not close the panel`);
        await toggle.click();
        await page.keyboard.press("Escape");
        check(!(await tocShown()), `${name}: Escape does not close the panel`);
        await toggle.click();
        await page.click('.vellum-toc-nav a:text-is("Gamma")');
        await page.locator("#vellum-toc").waitFor({ state: "hidden", timeout: 30000 }).catch(() => {});
        check(!(await tocShown()), `${name}: a link does not close the panel`);
        for (const width of [600, 360]) {
          await page.setViewportSize({ width, height: 800 });
          await page.waitForTimeout(200);
          const o = await overflow();
          check(o.bar <= 0 && o.page <= 0 && o.pane <= 0, `${name}: sideways overflow at ${width}px: ${JSON.stringify(o)}`);
        }

        await page.setViewportSize({ width: 1440, height: 900 });
        await sectionMemory(page, name, dir, origin);
        await foldIdentity(page, name, dir, origin);

        // A document without headings has no panel and no toggle.
        await page.goto(origin + plain);
        await page.waitForSelector(".vellum-article p");
        await page.waitForTimeout(300);
        check(!(await page.locator("#vellum-toc").isVisible()), `${name}: a document without headings shows the panel`);
        check(!(await page.locator('[data-vellum="toc-toggle"]').isVisible()), `${name}: a document without headings shows the toggle`);
        check(!(await page.locator(".vellum-doc").evaluate((e) => e.classList.contains("is-titled"))), `${name}: a document without a title shows one`);

        // A file deleted under an open page, then recreated. Back within
        // the grace period (2s, GONE_GRACE_MS in chrome.js) it was saved:
        // the page updates as for any edit and no message ever shows. Gone
        // longer, the page keeps the deleted text, the message says which
        // state the path is in, and only Reload shows the new file.
        const churn = path.join(dir, `churn-${name}.md`);
        const write = (body) => fs.writeFileSync(churn, "# Churn\n\n" + body + "\n");
        // Record any moment the message is up, across the reloads an edit
        // causes, so a flash between two checks is still caught.
        await page.addInitScript(() => {
          document.addEventListener("DOMContentLoaded", () => {
            const g = document.getElementById("vellum-gone");
            if (!g) return;
            const note = () => {
              if (!g.hidden) sessionStorage.setItem("journey-gone-seen", document.getElementById("vellum-gone-title").textContent);
            };
            new MutationObserver(note).observe(g, { attributes: true, attributeFilter: ["hidden"] });
            note();
          });
        });
        write("Original text.");
        await page.goto(origin + churn);
        await page.waitForSelector(".vellum-article p");
        await page.waitForTimeout(600);
        await page.evaluate(() => sessionStorage.removeItem("journey-gone-seen"));
        const gone = page.locator("#vellum-gone");
        const goneTitle = () => page.locator("#vellum-gone-title").innerText();
        const reload = page.locator("#vellum-gone-reload");
        const goneIs = async (title, why) => {
          try {
            await page.waitForFunction(
              (t) => {
                const g = document.getElementById("vellum-gone");
                return g && !g.hidden && document.getElementById("vellum-gone-title").textContent === t;
              },
              title,
              { timeout: 5000 },
            );
          } catch (e) {
            failures.push(`${name}: ${why}: message is ${(await gone.isVisible()) ? JSON.stringify(await goneTitle()) : "hidden"}, want ${JSON.stringify(title)}`);
            return false;
          }
          return true;
        };
        const shownText = () => page.locator(".vellum-article").innerText();
        const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
        const DELETED = "This file was deleted.";
        const NEWER = "A new version of this file exists.";
        const GRACE = 2000;
        const shows = async (want, why) => {
          try {
            await page.waitForFunction((t) => document.querySelector(".vellum-article") && document.querySelector(".vellum-article").innerText.includes(t), want, { timeout: 5000 });
          } catch (e) {
            failures.push(`${name}: ${why}: the page does not show ${JSON.stringify(want)}`);
            return;
          }
          // Past the grace period: a held message would be up by now.
          await sleep(GRACE + 500);
          check(!(await gone.isVisible()), `${name}: ${why}: the message is up`);
          check(decodeURI(new URL(page.url()).pathname) === churn, `${name}: ${why}: the page moved to ${page.url()}`);
        };

        // Saves that replace the file at the path: each is an edit.
        fs.rmSync(churn);
        write("Fast one.");
        await shows("Fast one.", "unlink then create");

        const tmp = path.join(dir, `.churn-${name}.tmp`);
        fs.writeFileSync(tmp, "# Churn\n\nFast two.\n");
        fs.renameSync(tmp, churn);
        await shows("Fast two.", "a rename-over save");

        fs.truncateSync(churn, 0);
        await sleep(30);
        fs.appendFileSync(churn, "# Churn\n\nFast three.\n");
        await shows("Fast three.", "truncate then write");

        // Moved aside, then written again (vim's backup-by-rename save).
        const aside = churn + "~";
        fs.renameSync(churn, aside);
        write("Fast four.");
        fs.rmSync(aside);
        await shows("Fast four.", "moved aside then written");

        await sleep(300);
        fs.rmSync(churn);
        await sleep(GRACE / 2);
        write("Fast five.");
        await shows("Fast five.", "back after half the grace period");

        for (let i = 0; i < 5; i++) {
          fs.rmSync(churn);
          await sleep(30);
          write("Churn " + i + " text.");
          await sleep(30);
        }
        await shows("Churn 4 text.", "after churn");
        const seen = await page.evaluate(() => sessionStorage.getItem("journey-gone-seen"));
        check(seen === null, `${name}: the message flashed up during saves: ${JSON.stringify(seen)}`);

        // Gone past the grace period: the message waits for it, then says so.
        fs.rmSync(churn);
        await sleep(GRACE / 2);
        check(!(await gone.isVisible()), `${name}: the message is up before the grace period ended`);
        await goneIs(DELETED, "after a delete");
        check(!(await reload.isVisible()), `${name}: a deleted file offers Reload`);
        check((await shownText()).includes("Churn 4 text."), `${name}: the page lost the deleted text`);

        // Back after that: a new version, shown only on Reload.
        await sleep(500);
        write("Second text.");
        await goneIs(NEWER, "a file recreated after the grace period");
        check(await reload.isVisible(), `${name}: a new version offers no Reload`);
        await sleep(500);
        check((await shownText()).includes("Churn 4 text."), `${name}: the page changed before Reload`);

        // Dismissed, then deleted again: the message returns, tracking the latest state.
        await page.locator('[data-vellum="gone-dismiss"]').click();
        check(!(await gone.isVisible()), `${name}: Dismiss leaves the message up`);
        fs.rmSync(churn);
        await goneIs(DELETED, "a second delete");
        check(!(await reload.isVisible()), `${name}: a second delete still offers Reload`);
        write("Third text.");
        await goneIs(NEWER, "a file recreated after a second delete");
        check((await shownText()).includes("Churn 4 text."), `${name}: the page changed before Reload`);

        // The button is whole at phone width: its label wraps, never clips.
        await page.setViewportSize({ width: 280, height: 700 });
        await page.waitForTimeout(150);
        if (!(await reload.count())) {
          failures.push(`${name}: the message has no Reload button`);
          continue;
        }
        const fit = await reload.evaluate((b) => {
          const r = b.getBoundingClientRect();
          const card = b.closest(".vellum-consent-card").getBoundingClientRect();
          return {
            clipped: b.scrollWidth > b.clientWidth + 1 || b.scrollHeight > b.clientHeight + 1,
            inside: r.left >= card.left && r.right <= card.right && r.left >= 0 && r.right <= window.innerWidth,
          };
        });
        check(!fit.clipped && fit.inside, `${name}: the Reload button is clipped at phone width: ${JSON.stringify(fit)}`);
        await page.setViewportSize({ width: 1440, height: 900 });

        if (process.env.VELLUM_JOURNEY_SHOTS) {
          await page.screenshot({ path: path.join(process.env.VELLUM_JOURNEY_SHOTS, `gone-new-${name}.png`) });
        }

        // Reload shows the latest file and clears the message.
        await reload.click();
        await page
          .waitForFunction(() => document.querySelector(".vellum-article") && document.querySelector(".vellum-article").innerText.includes("Third text."), null, { timeout: 5000 });
        check((await shownText()).includes("Third text."), `${name}: Reload did not show the new version`);
        check(!(await page.locator("#vellum-gone").isVisible()), `${name}: the message survives Reload`);
      } finally {
        await browser.close();
      }
    }
  } finally {
    server.kill();
    fs.rmSync(dir, { recursive: true, force: true });
  }
  if (failures.length) {
    failures.forEach((f) => console.error("FAIL: " + f));
    process.exitCode = 1;
  } else {
    console.log("PASS: " + (process.env.VELLUM_JOURNEY_ONLY || "viewer chrome and reader place"));
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
