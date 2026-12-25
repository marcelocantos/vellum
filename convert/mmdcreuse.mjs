// One confined Chromium for every diagram this process renders.
// node --import <embedded hook data URL> --input-type=module --eval <embedded worker>
// The hook rewrites mermaid-cli and exports vellumReuseBrowser only when
// it recognised that install. Diagrams are pages on that browser, not
// new browser processes (🎯T111).
import { createInterface } from "node:readline";
import { pathToFileURL } from "node:url";

const entry = process.env.VELLUM_MMDC_ENTRY;
if (!entry) {
  process.stderr.write("vellum: renderer not confined (mmdc entry missing)\n");
  process.exit(1);
}

let mod;
try {
  mod = await import(pathToFileURL(entry).href);
} catch (err) {
  process.stderr.write(
    `vellum: renderer not confined (the confine hook did not recognise this mermaid-cli): ${err}\n`,
  );
  process.exit(1);
}

if (
  typeof mod.vellumReuseBrowser !== "function" ||
  typeof mod.renderMermaid !== "function"
) {
  process.stderr.write(
    "vellum: renderer not confined (the confine hook did not recognise this mermaid-cli)\n",
  );
  process.exit(1);
}

let browser;
try {
  browser = await mod.vellumReuseBrowser();
} catch (err) {
  process.stderr.write(
    `vellum: renderer not confined (the confine hook did not recognise this mermaid-cli): ${err}\n`,
  );
  process.exit(1);
}

try {
  const token = globalThis.__vellumMermaidConfirm?.();
  if (!token) {
    throw new Error("vellum: renderer not confined (the confine hook did not recognise this mermaid-cli)");
  }
  process.stdout.write(JSON.stringify({ ready: true, token }) + "\n");

  const rl = createInterface({ input: process.stdin, crlfDelay: Infinity });
  // Leave when asked. Puppeteer's own SIGTERM handler closes the browser
  // and keeps node running, so vellum would have to wait and then kill.
  process.once("SIGTERM", () => {
    rl.close();
    process.stdin.destroy();
  });
  for await (const line of rl) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    let req;
    try {
      req = JSON.parse(trimmed);
    } catch (err) {
      process.stdout.write(
        JSON.stringify({ ok: false, error: String(err) }) + "\n",
      );
      continue;
    }
    try {
      // Same options mmdc's CLI uses for one diagram: white background,
      // embedded fonts, deviceScaleFactor 2 for PNG and 1 for SVG, and
      // the SVG id vellum asks for. theme is left unset, as the CLI does
      // when --theme is omitted.
      //
      // Lock security, raw CSS and values interpolated into CSS across
      // all Mermaid diagram config forms. A diagram can choose a built-in
      // theme and can still use SVG text labels.
      const scale = req.format === "png" ? 2 : 1;
      const opts = {
        backgroundColor: "white",
        fontEmbed: true,
        mermaidConfig: {
          theme: undefined,
          securityLevel: "strict",
          secure: [
            "secure", "securityLevel", "startOnLoad", "maxTextSize",
            "suppressErrorRendering", "maxEdges", "themeCSS", "themeVariables",
            "fontFamily", "altFontFamily",
          ],
        },
        viewport: { width: 0, height: 0, deviceScaleFactor: scale },
      };
      if (req.svgId) opts.svgId = req.svgId;
      const { data } = await mod.renderMermaid(
        browser,
        req.src,
        req.format,
        opts,
      );
      process.stdout.write(
        JSON.stringify({
          id: req.id,
          ok: true,
          data: Buffer.from(data).toString("base64"),
        }) + "\n",
      );
    } catch (err) {
      process.stdout.write(
        JSON.stringify({
          id: req.id,
          ok: false,
          error: err instanceof Error ? err.stack || err.message : String(err),
        }) + "\n",
      );
    }
  }
} finally {
  await browser.close();
}
