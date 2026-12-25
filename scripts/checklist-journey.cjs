// Checklist journey: in Chrome and Firefox at phone width, through the remote
// reader of a real serve-view, a ticked item moves into a collapsed Done
// section after its list and an unticked one returns to its place.
//
// Two readers are started. One has task write-back off (the default): ticks
// are kept in the browser, the page says so, and nothing is ever sent to the
// reader or written to the file. The other has `task_writeback: true`: each
// tick flips one marker in the file. Both must keep the file's own order
// (display only), survive a reload, and refuse what they should.
//
// The rule under test: the file's line order is never changed. Items are
// ticked 3, 1, 2 and 2 is unticked; the open list and the Done list both
// follow file order, and the file's lines differ from the original only in
// their markers.
//
// Playwright comes from editor/node_modules (`npm ci` there), with Chrome and
// Playwright's Firefox (npx playwright install firefox).
const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");
const { spawn, execFileSync } = require("node:child_process");
const { freePort, isolatedEnv } = require("./journey-home.cjs");
const pw = require(path.join(__dirname, "..", "editor", "node_modules", "playwright"));

const PHONE = { width: 390, height: 844 };
const failures = [];
function check(ok, message) {
  if (!ok) failures.push(message);
}
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const original = [
  "# Release checklist",
  "",
  "## Group A",
  "",
  "- [ ] item-1 first",
  "- [ ] item-2 second",
  "- [ ] item-3 third",
  "- [ ] item-4 fourth",
  "- [x] item-5 fifth, ticked in the file",
  "",
  "Some prose between the groups.",
  "",
  "## Group B",
  "",
  "- [ ] other-1",
  "- [ ] other-2",
  "",
].join("\n");

// The marker is the only thing a tick may change on a line.
function stripMarkers(text) {
  return text.replace(/^(\s*[-*+] )\[[ xX]\]/gm, "$1[?]");
}

async function startReader(dir, name, writeback) {
  const home = path.join(dir, name + "-home");
  const work = path.join(dir, name + "-work");
  fs.mkdirSync(path.join(home, ".config", "vellum"), { recursive: true });
  fs.mkdirSync(work, { recursive: true });
  const viewPort = await freePort();
  const remotePort = await freePort();
  const remote = "http://127.0.0.1:" + remotePort;
  fs.writeFileSync(
    path.join(home, ".config", "vellum", "config.yaml"),
    [
      "viewer:",
      "  remote:",
      "    url: " + remote,
      "    addr: 127.0.0.1:" + remotePort,
      "    folders:",
      "      - " + work,
      writeback ? "    task_writeback: true" : "",
      "",
    ].join("\n"),
  );
  const doc = path.join(work, "checklist.md");
  fs.writeFileSync(doc, original);
  const secret = path.join(dir, name + "-outside.md");
  fs.writeFileSync(secret, "# Outside\n\n- [ ] not yours\n");
  const server = spawn(process.env.VELLUM_BINARY || "./vellum", ["serve-view", "--addr", "127.0.0.1:" + viewPort], {
    stdio: "inherit",
    env: isolatedEnv({ HOME: home }),
  });
  for (let attempt = 0; ; attempt++) {
    try {
      const response = await fetch(remote + "/healthz");
      await response.body.cancel();
      if (response.ok) break;
    } catch (e) {}
    if (attempt >= 100 || server.exitCode !== null) throw Error("the reader on " + remote + " did not start");
    await sleep(100);
  }
  return { server, remote, doc, secret, url: remote + "/view?path=" + encodeURIComponent(doc) };
}

// What the page shows: for each list, its open items and its Done items in
// the order they appear, and the Done summary.
function groups(page) {
  return page.evaluate(() => {
    const text = (li) => {
      const c = li.cloneNode(true);
      c.querySelectorAll("ul, ol, details").forEach((n) => n.remove());
      return c.textContent.replace(/\s+/g, " ").trim().split(" ")[0];
    };
    return Array.from(document.querySelectorAll(".vellum-article details.vellum-done")).map((det) => {
      const list = det.previousElementSibling;
      return {
        open: Array.from(list.querySelectorAll(":scope > li")).map(text),
        done: Array.from(det.querySelectorAll(":scope > .vellum-done-list > li")).map(text),
        summary: det.querySelector("summary").textContent,
        expanded: det.open,
        listHidden: list.hidden,
      };
    });
  });
}

async function until(page, want, label, ms = 5000) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    // A page that is reloading has no document to read yet.
    last = await groups(page).catch((e) => (/context was destroyed|navigation/i.test(e.message) ? [] : Promise.reject(e)));
    if (last.length && want(last)) return last;
    if (Date.now() > end) {
      failures.push(label + ": " + JSON.stringify(last));
      return last;
    }
    await sleep(50);
  }
}

// Waits on a condition itself, never on a guess at how long it takes: a
// loaded machine makes every fixed delay wrong, in one direction or the other.
async function waitUntil(read, ok, label, ms = 30000) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    last = await read().catch((e) => (/context was destroyed|navigation/i.test(e.message) ? undefined : Promise.reject(e)));
    if (last !== undefined && ok(last)) return last;
    if (Date.now() > end) {
      failures.push(label + ": " + JSON.stringify(last));
      return last;
    }
    await sleep(50);
  }
}

const eq = (a, b) => JSON.stringify(a) === JSON.stringify(b);

function box(page, label) {
  return page.locator("li.task-list-item", { hasText: label }).locator("input[type=checkbox]").first();
}

async function open(page, url) {
  await page.goto(url);
  await page.waitForSelector(".vellum-article details.vellum-done");
}

async function noSideways(page, label) {
  const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  check(over <= 1, label + ": the page scrolls sideways by " + over + "px at phone width");
}

// The triangle left of the Done label, as drawn: which way it points, how
// far its colour stands from the page behind it, and where it sits.
function triangle(page, index) {
  return page.evaluate((i) => {
    const sum = document.querySelectorAll(".vellum-article details.vellum-done > summary")[i];
    const mark = getComputedStyle(sum, "::before");
    if (mark.content === "none") return { drawn: false };
    const rgb = (colour) => {
      const c = document.createElement("canvas");
      c.width = c.height = 1;
      const x = c.getContext("2d", { willReadFrequently: true });
      x.fillStyle = colour;
      x.fillRect(0, 0, 1, 1);
      return Array.from(x.getImageData(0, 0, 1, 1).data);
    };
    const lum = (c) => {
      const [r, g, b] = c.map((v) => (v / 255 <= 0.03928 ? v / 255 / 12.92 : Math.pow((v / 255 + 0.055) / 1.055, 2.4)));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    let behind = [255, 255, 255, 255];
    for (let el = sum; el; el = el.parentElement) {
      const c = rgb(getComputedStyle(el).backgroundColor);
      if (c[3] > 0) {
        behind = c;
        break;
      }
    }
    const a = lum(rgb(mark.borderLeftColor));
    const b = lum(behind);
    const box = sum.getBoundingClientRect();
    // Only the left border is coloured, so unturned it points right, and a
    // quarter turn on points it down. matrix(a, b, ...): b is the turn's sine.
    const sine = mark.transform === "none" ? 0 : parseFloat(mark.transform.split(",")[1]);
    const solid = (side) => rgb(mark["border" + side + "Color"])[3] > 0;
    return {
      drawn: parseFloat(mark.borderLeftWidth) >= 5 && solid("Left") && !solid("Top") && !solid("Bottom") && parseFloat(mark.borderRightWidth) === 0,
      points: Math.abs(sine) < 0.1 ? "right" : sine > 0.9 ? "down" : "nowhere (" + mark.transform + ")",
      beforeLabel: mark.marginRight !== "0px" && box.left + parseFloat(mark.marginLeft) + parseFloat(mark.borderLeftWidth) < box.left + box.width / 2,
      contrast: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      x: box.left + parseFloat(mark.marginLeft) + parseFloat(mark.borderLeftWidth) / 2,
      y: box.top + box.height / 2,
    };
  }, index);
}

// The triangle says the Done section opens: right, at the label, while it is
// closed, down while it is open, plain to see in light and dark, and a tap on it is a tap
// on the label. A group with nothing done has nothing to open and no triangle.
async function triangleJourney(page, label) {
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    const c = await triangle(page, 0);
    check(c.drawn && c.beforeLabel && c.points === "right", label + ": the closed Done section has no triangle left of its label pointing right in " + scheme + ": " + JSON.stringify(c));
    check(c.contrast >= 3, label + ": the triangle is too faint in " + scheme + ": contrast " + (c.contrast || 0).toFixed(2));
  }
  await page.emulateMedia({ colorScheme: null });
  check(!(await triangle(page, 1)).drawn, label + ": a group with nothing done shows a triangle");
  let c = await triangle(page, 0);
  if (!c.drawn) return;
  await page.mouse.click(c.x, c.y);
  await until(page, (x) => x[0].expanded, label + ": a tap on the triangle did not open the Done section");
  c = await waitUntil(() => triangle(page, 0), (t) => t.points === "down", label + ": the open Done section's triangle does not point down");
  check(c.points === "down", label + ": the open Done section's triangle does not point down: " + JSON.stringify(c));
  await page.mouse.click(c.x, c.y);
  await until(page, (x) => !x[0].expanded, label + ": a tap on the triangle did not close the Done section");
  c = await waitUntil(() => triangle(page, 0), (t) => t.points === "right", label + ": the triangle did not turn back when the section closed");
  check(c.points === "right", label + ": the triangle did not turn back when the section closed: " + JSON.stringify(c));
}

async function writeBackJourney(browser, name, reader) {
  const ctx = await browser.newContext({ viewport: PHONE });
  // Consent to edit the file is asked once; the journey has already given it.
  await ctx.addInitScript(() => localStorage.setItem("vellum-task-edit", "1"));
  const page = await ctx.newPage();
  page.on("pageerror", (e) => failures.push(name + ": page error " + e.message));
  const posts = [];
  page.on("request", (r) => {
    if (r.method() === "POST") posts.push(r.url());
  });
  await open(page, reader.url);
  const label = name + " (write-back)";

  const note = await page.locator(".vellum-tasks-note").innerText();
  check(note.includes("Ticks are saved to the file"), label + ": the page does not say ticks are saved to the file: " + note);
  check(!note.includes("cannot change"), label + ": the page claims it cannot change the file: " + note);
  let g = await groups(page);
  check(
    eq(g[0].open, ["item-1", "item-2", "item-3", "item-4"]) && eq(g[0].done, ["item-5"]) && g[0].summary === "Done (1 of 5)" && !g[0].expanded,
    label + ": group A starts wrong: " + JSON.stringify(g[0]),
  );
  check(eq(g[1].open, ["other-1", "other-2"]) && g[1].done.length === 0 && g[1].summary === "0 of 2 done", label + ": group B starts wrong: " + JSON.stringify(g[1]));
  await noSideways(page, label);

  // Tick 3, then 1, then 2, then untick 2.
  for (const item of ["item-3", "item-1", "item-2"]) {
    await box(page, item).check();
  }
  g = await until(page, (x) => eq(x[0].open, ["item-4"]) && eq(x[0].done, ["item-1", "item-2", "item-3", "item-5"]), label + ": after ticking 3, 1, 2");
  check(g[0].summary === "Done (4 of 5)", label + ": count after three ticks: " + g[0].summary);
  check(!g[0].expanded, label + ": the Done section opened by itself");
  await page.locator("details.vellum-done > summary").first().click();
  await box(page, "item-2").uncheck();
  g = await until(page, (x) => eq(x[0].open, ["item-2", "item-4"]) && eq(x[0].done, ["item-1", "item-3", "item-5"]), label + ": after unticking 2");
  check(g[0].summary === "Done (3 of 5)", label + ": count after unticking: " + g[0].summary);

  // The file: markers only. Lines never move.
  const finalText = original.replace("- [ ] item-1", "- [x] item-1").replace("- [ ] item-3", "- [x] item-3");
  await waitUntil(async () => fs.readFileSync(reader.doc, "utf8"), (text) => text === finalText && posts.length >= 4, label + ": the file never reached items 1, 3 and 5 ticked after four writes");
  const after = fs.readFileSync(reader.doc, "utf8");
  check(stripMarkers(after) === stripMarkers(original), label + ": the file's lines changed beyond their markers:\n" + after);
  check(
    after ===
      original
        .replace("- [ ] item-1", "- [x] item-1")
        .replace("- [ ] item-3", "- [x] item-3"),
    label + ": the file is not item 1, 3 and 5 ticked in place:\n" + after,
  );
  check(posts.length === 4, label + ": expected 4 writes, saw " + posts.length);

  // Reload persistence.
  await page.reload();
  await page.waitForSelector(".vellum-article details.vellum-done");
  g = await groups(page);
  check(eq(g[0].open, ["item-2", "item-4"]) && eq(g[0].done, ["item-1", "item-3", "item-5"]), label + ": after reload: " + JSON.stringify(g[0]));
  await noSideways(page, label + " after reload");

  // Unticking an item inside Done puts it back among the open ones, in file order.
  check(g[0].expanded, label + ": the Done section the reader opened closed itself on reload");
  await box(page, "item-1").uncheck();
  g = await until(page, (x) => eq(x[0].open, ["item-1", "item-2", "item-4"]) && eq(x[0].done, ["item-3", "item-5"]), label + ": item 1 back among the open items");

  // A concurrent edit: another editor rewrites item 4 while this page is
  // open (its watch is held back so the page cannot reload first).
  const stale = await ctx.newPage();
  await stale.routeWebSocket(/_vellum\/watch/, () => {});
  await open(stale, reader.url);
  const edited = fs.readFileSync(reader.doc, "utf8").replace("item-4 fourth", "item-4 fourth, reworded elsewhere");
  fs.writeFileSync(reader.doc, edited);
  const later = new Date(Date.now() + 2000);
  fs.utimesSync(reader.doc, later, later);
  // click, not check(): the refused tick reverts at once, which check() would report as a failed click.
  await box(stale, "item-4").click();
  await waitUntil(
    () => stale.locator("#vellum-status").innerText().catch(() => ""),
    (text) => /reload/i.test(text) && /changed|moved|line/i.test(text),
    label + ": a stale tick was not refused visibly",
  );
  const status = await stale.locator("#vellum-status").innerText().catch(() => "");
  check(/reload/i.test(status) && /changed|moved|line/i.test(status), label + ": a stale tick was not refused visibly: " + JSON.stringify(status));
  g = await groups(stale);
  check(g[0].open.includes("item-4"), label + ": the refused item left the open list: " + JSON.stringify(g[0]));
  check(fs.readFileSync(reader.doc, "utf8") === edited, label + ": a refused tick changed the file");

  // A path outside the served folders is refused, even from a real page
  // carrying its own token; so is the page for it. Asked from the stale
  // page: the edit above reloads any page whose watch is live, which would
  // cut the request off.
  const token = await stale.locator(".vellum-chrome").getAttribute("data-task-token");
  const verdict = await stale.evaluate(
    async ({ outside, token }) => {
      const r = await fetch("/_vellum/task-toggle?path=" + encodeURIComponent(outside) + "&index=0&line=3&checked=0&stamp=x", {
        method: "POST",
        headers: { "X-Vellum-CSRF": token },
      });
      const view = await fetch("/view?path=" + encodeURIComponent(outside));
      return [r.status, view.status];
    },
    { outside: reader.secret, token },
  );
  check(verdict[0] === 403 && verdict[1] === 403, label + ": outside the roots answered " + JSON.stringify(verdict));
  await stale.close();
  check(fs.readFileSync(reader.secret, "utf8") === "# Outside\n\n- [ ] not yours\n", label + ": the file outside the roots changed");

  // A stamp is a modification time and a size. After the watch has caught
  // up with this page's own writes, an edit that arrives carrying the
  // stamp of an earlier write of its own is someone else's (a restore, a
  // tool that keeps times) and must reload the page, not be mistaken for
  // it. Two ticks give two stamps; the third state has the first's time.
  const mine = await ctx.newPage();
  // The stamps this page's own watch socket has been sent.
  const watched = [];
  mine.on("websocket", (ws) =>
    ws.on("framereceived", (f) => {
      const m = /^stamp (\d+ \d+)/.exec(String(f.payload));
      if (m) watched.push(m[1]);
    }),
  );
  // The writes this page has had answered.
  let answered = 0;
  mine.on("response", (r) => {
    if (r.request().method() === "POST") r.finished().then(() => answered++, () => {});
  });
  await open(mine, reader.url);
  const mtime = () => fs.statSync(reader.doc, { bigint: true }).mtimeNs;
  const startedAt = mtime();
  await box(mine, "item-4").check();
  let firstWrite = mtime();
  for (let i = 0; i < 100 && firstWrite === startedAt; i++) {
    await sleep(50);
    firstWrite = mtime();
  }
  check(firstWrite !== startedAt, label + ": the tick did not reach the file");
  // The ticked item sits in the closed Done section; open it to untick.
  await until(mine, (x) => x[0].done.includes("item-4"), label + ": item 4 did not move to Done");
  const summary = mine.locator("details.vellum-done > summary").first();
  if (!(await mine.locator("details.vellum-done").first().evaluate((d) => d.open))) await summary.click();
  await box(mine, "item-4").uncheck();
  // The page has caught up once its watch reports the stamp the file has now.
  const nowStamp = () => {
    const st = fs.statSync(reader.doc, { bigint: true });
    return st.mtimeNs + " " + st.size;
  };
  await waitUntil(async () => watched.slice(-1)[0], (last) => last === nowStamp(), label + ": the page's watch never reported the file's current stamp");
  // It adopts that stamp as its own when the answer to its write arrives,
  // so the watch alone does not say it has caught up.
  await waitUntil(async () => answered, (n) => n >= 2, label + ": the page's two writes were not both answered");
  await mine.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  const current = fs.readFileSync(reader.doc, "utf8");
  const restored = current.replace("- [x] item-3", "- [ ] item-3");
  check(restored !== current && restored.length === current.length, label + ": the fixture has no item 3 to restore");
  fs.writeFileSync(reader.doc, restored);
  execFileSync("python3", ["-I", "-c", "import os,sys; n=int(sys.argv[2]); os.utime(sys.argv[1], ns=(n, n))", reader.doc, firstWrite.toString()]);
  await until(mine, (x) => x[0].open.includes("item-3"), label + ": an edit with an earlier own write's stamp was taken for our own and did not reload the page");
  await mine.close();
  await ctx.close();
}

async function localJourney(browser, name, reader) {
  const ctx = await browser.newContext({ viewport: PHONE });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => failures.push(name + ": page error " + e.message));
  const posts = [];
  page.on("request", (r) => {
    if (r.method() !== "GET" && r.method() !== "HEAD") posts.push(r.method() + " " + r.url());
  });
  await open(page, reader.url);
  const label = name + " (local ticks)";

  const note = await page.locator(".vellum-tasks-note").innerText();
  check(/stay in this browser/.test(note) && /cannot change the file/.test(note), label + ": the page does not say ticks stay here: " + note);
  const noConsent = await page.locator("#vellum-consent").isHidden();
  check(noConsent, label + ": a consent to edit the file is showing");
  await triangleJourney(page, label);

  for (const item of ["item-3", "item-1", "item-2"]) {
    await box(page, item).check();
  }
  // Item 5 is ticked in the file, so it sits in the closed Done section.
  await page.locator("details.vellum-done > summary").first().click();
  await box(page, "item-5").uncheck();
  let g = await until(page, (x) => eq(x[0].open, ["item-4", "item-5"]) && eq(x[0].done, ["item-1", "item-2", "item-3"]), label + ": after 3, 1, 2 ticked and 5 unticked");
  check(g[0].summary === "Done (3 of 5)", label + ": count: " + g[0].summary);
  await box(page, "item-2").uncheck();
  g = await until(page, (x) => eq(x[0].open, ["item-2", "item-4", "item-5"]) && eq(x[0].done, ["item-1", "item-3"]), label + ": after unticking 2");

  await page.reload();
  await page.waitForSelector(".vellum-article details.vellum-done");
  g = await groups(page);
  check(eq(g[0].open, ["item-2", "item-4", "item-5"]) && eq(g[0].done, ["item-1", "item-3"]), label + ": ticks did not survive a reload: " + JSON.stringify(g[0]));
  check(fs.readFileSync(reader.doc, "utf8") === original, label + ": the file was changed by a local tick");
  check(posts.length === 0, label + ": the page sent " + JSON.stringify(posts));
  await noSideways(page, label);

  // Ticks kept in the browser belong to the list as it was ticked. Once an
  // item in it is reworded the list starts again from the file; the old
  // ticks do not come back if the text does.
  fs.writeFileSync(reader.doc, original.replace("item-4 fourth", "item-4 fourth, reworded"));
  await page.reload();
  await page.waitForSelector(".vellum-article details.vellum-done");
  g = await groups(page);
  check(
    eq(g[0].open, ["item-1", "item-2", "item-3", "item-4"]) && eq(g[0].done, ["item-5"]),
    label + ": ticks made against another version of the list showed on the reworded one: " + JSON.stringify(g[0]),
  );
  fs.writeFileSync(reader.doc, original);
  await page.reload();
  await page.waitForSelector(".vellum-article details.vellum-done");
  g = await groups(page);
  check(
    eq(g[0].open, ["item-1", "item-2", "item-3", "item-4"]) && eq(g[0].done, ["item-5"]),
    label + ": ticks for a list that had changed came back with its old text: " + JSON.stringify(g[0]),
  );
  await box(page, "item-3").check();
  await box(page, "item-1").check();
  await until(page, (x) => eq(x[0].done, ["item-1", "item-3", "item-5"]), label + ": ticking after the list came back");

  // The switch turns the grouping off: everything back in file order.
  await page.locator(".vellum-tasks-switch").click();
  g = await groups(page);
  const all = await page.evaluate(() => Array.from(document.querySelectorAll(".vellum-article ul > li.task-list-item")).map((li) => li.textContent.trim().split(" ")[0]));
  check(eq(all.slice(0, 5), ["item-1", "item-2", "item-3", "item-4", "item-5"]), label + ": with grouping off the items are not in file order: " + JSON.stringify(all));
  await ctx.close();
}

(async () => {
  const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "vellum-checklist-journey-")));
  const readers = [];
  try {
    const off = await startReader(dir, "off", false);
    readers.push(off);
    const on = await startReader(dir, "on", true);
    readers.push(on);
    const browsers = [["chromium", { channel: "chrome" }], ["firefox", {}]].filter(([n]) => !process.env.VELLUM_JOURNEY_BROWSER || process.env.VELLUM_JOURNEY_BROWSER === n);
    for (const [name, opts] of browsers) {
      const browser = await pw[name].launch({ headless: true, ...opts });
      try {
        // Each engine starts from the original file.
        fs.writeFileSync(on.doc, original);
        await writeBackJourney(browser, name, on);
        await localJourney(browser, name, off);
        console.log(name + ": checklist journey finished");
      } finally {
        await browser.close();
      }
    }
  } finally {
    for (const r of readers) r.server.kill("SIGTERM");
  }
  if (failures.length) {
    console.error("FAIL:\n" + failures.join("\n"));
    process.exit(1);
  }
  console.log("PASS: checklist journey");
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
