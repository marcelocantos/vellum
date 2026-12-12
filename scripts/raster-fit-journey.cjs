// Raster fit journey: a standalone screenshot grows until the text Vision
// reads in it reaches reading size, and no further than 2 CSS pixels per
// CSS pixel of the image or the room beside the gutters. A photo with no
// text stays at its natural width, as does an image in a sentence and one
// the author sized.
//
// The fixtures are drawn by internal/rasterfit/cmd/rasterpng. Vision
// measures the 8px text at about 10px (so it grows, short of 2:1) and the
// 5px text at 6px (reading size and the 2:1 cap meet at twice the width).
// At a narrow window the room is tighter than 2:1, so the tiny image
// stops at the room.
//
// Playwright comes from editor/node_modules.
const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");
const { spawn, spawnSync } = require("node:child_process");
const { freePort, isolatedEnv } = require("./journey-home.cjs");
const pw = require(path.join(__dirname, "..", "editor", "node_modules", "playwright"));

const widths = [1400, 700];
const gutter = 32;
const tolerance = 4;

const markdown = [
  "# Raster fit",
  "",
  "Prose sets the reading column. ".repeat(12),
  "",
  "![small](small.png)",
  "",
  '<p><img src="small.png" alt="responsive" srcset="small.png 2x" data-vellum-density="1" data-vellum-author-sized=""></p>',
  "",
  "![tiny](tiny.png)",
  "",
  "![large](large.png)",
  "",
  "![photo](photo.jpg)",
  "",
  "![retina](tiny@2x.png)",
  "",
  "A sentence with ![inline](small.png) in it.",
  "",
  '<p><img src="tiny.png" alt="sized" width="120"></p>',
  "",
  '<p><img src="tiny.png" alt="inline-sized" style="width: 128px"></p>',
  "",
].join("\n");

function measurePage({ gutter }) {
  const scroll = document.querySelector(".vellum-scroll");
  const panel = scroll.getBoundingClientRect();
  const prose = document.querySelector(".vellum-article > p").getBoundingClientRect();
  const room = { left: panel.left + gutter, right: panel.left + scroll.clientWidth - gutter };
  const images = {};
  document.querySelectorAll(".vellum-article img").forEach((img) => {
    const b = img.getBoundingClientRect();
    images[img.alt] = {
      left: b.left,
      right: b.right,
      width: b.width,
      natural: img.naturalWidth,
      fitNatural: parseFloat(img.style.getPropertyValue("--vellum-svg-natural")),
    };
  });
  return {
    overflow: scroll.scrollWidth - scroll.clientWidth,
    room,
    prose: { left: prose.left, width: prose.width },
    images,
  };
}

(async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "vellum-raster-fit-"));
  const rasterpng = process.env.RASTERPNG;
  if (!rasterpng) throw new Error("RASTERPNG is not set");
  const made = spawnSync(rasterpng, ["-dir", dir], { encoding: "utf8" });
  if (made.status !== 0) throw new Error(made.stderr || "rasterpng failed");
  // The Blue Marble, NASA Johnson Space Center, AS17-148-22727 (resized).
  // https://science.nasa.gov/svs/the-blue-marble-from-apollo-17-101/
  fs.copyFileSync(path.join(__dirname, "..", "test", "blue-marble.jpg"), path.join(dir, "photo.jpg"));
  fs.copyFileSync(path.join(dir, "tiny.png"), path.join(dir, "tiny@2x.png"));
  const file = path.join(dir, "fit.md");
  fs.writeFileSync(file, markdown);
  const port = await freePort();
  const server = spawn(process.env.VELLUM_BINARY || "./vellum", ["serve-view", "--addr", "127.0.0.1:" + port], {
    stdio: "inherit",
    env: isolatedEnv({ HOME: path.join(dir, "home") }),
  });
  const failures = [];

  async function open(browser, width) {
    const page = await browser.newPage({ viewport: { width, height: 900 } });
    let releaseFit;
    const pending = new Promise((resolve) => { releaseFit = resolve; });
    await page.route((url) => url.pathname.endsWith("/svg-fit"), async (route) => {
      await pending;
      await route.continue();
    });
    for (let attempt = 0; ; attempt++) {
      try {
        await page.goto(`http://127.0.0.1:${port}${file}`);
        break;
      } catch (e) {
        if (attempt >= 50) throw e;
        await new Promise((r) => setTimeout(r, 100));
      }
    }
    return { page, releaseFit };
  }

  try {
    for (const [name, opts] of [
      ["chromium", { channel: "chrome" }],
      ["firefox", {}],
    ]) {
      const browser = await pw[name].launch({ headless: true, ...opts });
      try {
        for (const width of widths) {
          const at = `${name} ${width}`;
          const fail = (msg) => failures.push(`${at}: ${msg}`);
          const { page, releaseFit } = await open(browser, width);
          page.on("pageerror", (e) => fail(`page error ${e.message}`));
          await page.evaluate(() => document.querySelectorAll(".vellum-article img").forEach((img) => (img.loading = "eager")));
          await page.waitForFunction(() => [...document.querySelectorAll(".vellum-article img")].every((img) => img.complete && img.naturalWidth > 0));
          const initial = await page.evaluate(measurePage, { gutter });
          if (Math.abs(initial.images.small.width - initial.images.small.natural) > tolerance) {
            fail("small screenshot was resized before the fit response");
          }
          const photoFit = page.waitForResponse((resp) => {
            const url = new URL(resp.url());
            return url.pathname.endsWith("/svg-fit") && url.searchParams.get("src") === "photo.jpg";
          });
          releaseFit();
          if ((await photoFit).status() !== 204) fail("photo had a positive OCR fit");
          await page.waitForFunction(() => !document.querySelector("[data-vellum-fit-pending]"), null, { timeout: 60000 });
          const r = await page.evaluate(measurePage, { gutter });
          const roomWidth = r.room.right - r.room.left;
          const near = (a, b) => Math.abs(a - b) <= tolerance;
          if (r.overflow > 1) fail(`page scrolls sideways by ${r.overflow}px`);

          const small = r.images.small;
          const responsive = r.images.responsive;
          const tiny = r.images.tiny;
          const large = r.images.large;
          const photo = r.images.photo;
          const retina = r.images.retina;
          const inline = r.images.inline;
          const sized = r.images.sized;
          const inlineSized = r.images["inline-sized"];
          if (!small || !responsive || !tiny || !large || !photo || !retina || !inline || !sized || !inlineSized) {
            fail("an image is missing");
          } else {
            if (!(small.width > small.natural + 30) || !(small.width < small.natural * 2 - 30)) {
              fail(`small text is ${small.width.toFixed(1)}px, natural ${small.natural} (want growth short of 2:1)`);
            }
            if (small.width > roomWidth + tolerance) fail(`small text is wider than the room (${roomWidth.toFixed(1)}px)`);
            if (!near(responsive.fitNatural, responsive.natural / 2) || !near(responsive.width, responsive.natural)) {
              fail(`2x srcset on the same file has ${responsive.fitNatural}px CSS width and drew at ${responsive.width.toFixed(1)}px, want ${responsive.natural / 2}px and ${responsive.natural}px`);
            }
            const cap = Math.min(roomWidth, tiny.natural * 2);
            if (!near(tiny.width, cap)) {
              fail(`tiny text is ${tiny.width.toFixed(1)}px, want ${cap.toFixed(1)} (room ${roomWidth.toFixed(1)}, 2:1 ${tiny.natural * 2})`);
            }
            if (roomWidth > tiny.natural * 2 + 30 && !(tiny.width < roomWidth - 30)) {
              fail(`tiny text filled the room instead of stopping at 2:1`);
            }
            if (tiny.natural * 2 > roomWidth + 30 && !(tiny.width < tiny.natural * 2 - 30)) {
              fail(`tiny text passed the room`);
            }
            if (!near(large.width, large.natural)) fail(`large text is ${large.width.toFixed(1)}px, natural ${large.natural}`);
            if (!near(photo.width, photo.natural)) fail(`photo is ${photo.width.toFixed(1)}px, natural ${photo.natural}`);
            if (!near(retina.fitNatural, retina.natural / 2) || !near(retina.width, retina.natural)) {
              fail(`2x name has ${retina.fitNatural}px CSS width and drew at ${retina.width.toFixed(1)}px, want ${retina.natural / 2}px and ${retina.natural}px`);
            }
            if (!near(inline.width, inline.natural)) fail(`inline image is ${inline.width.toFixed(1)}px, natural ${inline.natural}`);
            if (!near(sized.width, 120)) fail(`author-sized image is ${sized.width.toFixed(1)}px, want 120`);
            if (!near(inlineSized.width, initial.images["inline-sized"].width) || !Number.isNaN(inlineSized.fitNatural)) {
              fail(`inline-sized image was resized from ${initial.images["inline-sized"].width}px to ${inlineSized.width}px`);
            }
            if (small.left < r.room.left - tolerance || small.right > r.room.right + tolerance) {
              fail(`small text outside the gutters`);
            }
          }
          await page.close();
        }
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
    console.log(`PASS: Chrome and Firefox at ${widths.join(", ")}px: small text grows, tiny text stops at 2:1 or the room, each image uses its own density, and the photo and author-sized images stay`);
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
