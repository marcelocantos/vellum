// T3 Code journey: in Chrome and Firefox, a Markdown document is read,
// followed, reloaded, ticked and edited inside a sandboxed frame that
// reaches a real serve-view only through a gateway applying the rules of
// T3 Code's plugin gateway (apps/server/src/plugins/PluginGatewayHttp.ts
// in the T3 Code plugin build, at 36fe4c0):
//
//   - a capability prefix, /api/plugin-panels/<token>/, over the plugin's
//     whole origin;
//   - a path is refused (400) if it has a raw space, backslash, ? or #, or
//     decodes to something with a space, a percent sign or a dot segment;
//   - only Accept and Content-Type reach the plugin, only Content-Type
//     comes back, with the gateway's own Content-Security-Policy and CORS
//     headers (allowed request headers: content-type, accept);
//   - a policy the plugin sends in T3-Content-Security-Policy is enforced
//     beside the gateway's, without its report directives; over 4 KiB the
//     request fails. The gateway says so to the plugin on every request
//     (x-t3-gateway-features: plugin-policy, from da5bd48). An older
//     gateway (64d6716) does neither, and the page is also loaded through
//     one of those;
//   - requests are limited to 1 MiB and responses to 8 MiB; an upstream
//     redirect is a 502;
//   - a WebSocket is relayed with no Origin.
//
// The gateway here is a stand-in written from that file, not T3 itself:
// what T3's own clients do with the card (dialog, sheet, hover) is not
// covered. Discovery checks the generated manifest and probes its endpoint
// before the journey dials the plugin socket, as T3's server does.
//
// Playwright comes from editor/node_modules (`npm ci` there), with Chrome
// and Playwright's Firefox. The diagram and math checks need mmdc and
// katex.
const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");
const http = require("node:http");
const net = require("node:net");
const zlib = require("node:zlib");
const { pathToFileURL } = require("node:url");
const { spawn } = require("node:child_process");
const { captureBrowserOpen, freePort, isolatedEnv, listenLoopback, readOpenToken } = require("./journey-home.cjs");
const pw = require(path.join(__dirname, "..", "editor", "node_modules", "playwright"));

const PREFIX = "/api/plugin-panels/";
const token = "0f8fad5b-d9cb-469f-a165-70867728950e";
const PLUGIN_POLICY_LIMIT = 4096;
const REQUEST_LIMIT = 1024 * 1024;
const RESPONSE_LIMIT = 8 * 1024 * 1024;
const SURFACE_ID = "link:markdown";
const PLUGIN_ID = "github.com/marcelocantos/vellum";
const LOOPBACK_HOSTS = new Set(["127.0.0.1", "localhost", "[::1]"]);

const failures = [];
function check(ok, message) {
  if (!ok) failures.push(message);
}

// normalizeLoopbackBaseUrl in T3's PluginManifests.ts (3030fc5f30).
function normalizeLoopbackBaseUrl(raw) {
  let url;
  try {
    url = new URL(raw);
  } catch {
    return undefined;
  }
  if (
    url.protocol !== "http:" ||
    !LOOPBACK_HOSTS.has(url.hostname) ||
    url.port === "" ||
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    url.pathname.length > 256
  ) {
    return undefined;
  }
  return url;
}

// The manifest schema and trust checks in PluginManifests.ts, restricted
// to the Vellum identity and the single instance created by this journey.
function readPluginEndpoint(file) {
  const dir = fs.statSync(path.dirname(file));
  const info = fs.lstatSync(file);
  if (
    !dir.isDirectory() || !info.isFile() || info.size > 4096 ||
    (typeof process.getuid === "function" &&
      (dir.uid !== process.getuid() || (dir.mode & 0o022) !== 0))
  ) {
    throw new Error("T3 would refuse the manifest file");
  }
  const manifest = JSON.parse(fs.readFileSync(file, "utf8"));
  const baseUrl = manifest?.connection?.baseUrl;
  if (
    !/^github\.com\+marcelocantos\+vellum\+[a-z0-9][a-z0-9._-]{0,31}\.json$/.test(path.basename(file)) ||
    manifest?.protocol !== 1 || manifest.id !== PLUGIN_ID ||
    typeof manifest.name !== "string" || manifest.name.length === 0 || manifest.name.length > 128 ||
    manifest.connection?.kind !== "server" || typeof baseUrl !== "string" || baseUrl.length > 2048
  ) {
    throw new Error("T3 would refuse the manifest fields");
  }
  const endpoint = normalizeLoopbackBaseUrl(baseUrl);
  if (!endpoint) throw new Error("T3 would refuse the advertised endpoint");
  return { endpoint, name: manifest.name };
}

// pluginRelativePath, as in PluginGatewaySessions.ts.
function pluginRelativePath(p) {
  if (!p.startsWith("/") || p.startsWith("//") || /[\\\u0000- ?#]/.test(p)) return false;
  try {
    const decoded = decodeURIComponent(p);
    return !/[\\%\u0000- ]/.test(decoded) && !decoded.split("/").some((part) => part === "." || part === "..");
  } catch (e) {
    return false;
  }
}

// pluginContentSecurityPolicy, as in PluginGatewayHttp.ts: undefined for
// none, null for one too long to carry.
function pluginPolicy(value) {
  if (value === undefined) return undefined;
  if (value.length > PLUGIN_POLICY_LIMIT) return null;
  const policies = value
    .split(",")
    .map((policy) =>
      policy
        .split(";")
        .map((d) => d.trim())
        .filter((d) => d !== "" && !/^report-(uri|to)(\s|$)/i.test(d))
        .join("; ")
    )
    .filter((policy) => policy !== "");
  return policies.length === 0 ? undefined : policies.join(", ");
}

const gatewayLog = [];
// legacy is the gateway before 36fe4c0: no data: fonts, and a plugin's
// policy header is ignored.
function gatewayHeaders(root, legacy) {
  const wsRoot = root.replace(/^http/, "ws");
  const fonts = legacy ? root : "data: " + root;
  return {
    "cache-control": "no-store",
    "referrer-policy": "no-referrer",
    "x-content-type-options": "nosniff",
    "access-control-allow-origin": "null",
    "access-control-allow-methods": "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS",
    "access-control-allow-headers": "content-type, accept",
    "content-security-policy": `sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline' 'wasm-unsafe-eval' ${root}; style-src 'unsafe-inline' ${root}; img-src data: blob: ${root}; font-src ${fonts}; connect-src ${root} ${wsRoot}; base-uri ${root}; form-action ${root}; frame-src 'none'; worker-src 'none'; object-src 'none'`,
  };
}

// The page T3 would be: it frames the card in the sandbox T3 uses and
// offers the bridge.
function hostPage(cardPath) {
  return `<!doctype html><meta charset="utf-8"><title>host</title>
<style>html,body{margin:0;height:100%}iframe{border:0;width:100%;height:100%;display:block}</style>
<iframe id="card" sandbox="allow-scripts allow-forms" src="${PREFIX}${token}${cardPath}"></iframe>
<script>
window.bridgeLog = [];
const frame = document.getElementById("card");
function init() {
  const channel = new MessageChannel();
  channel.port1.onmessage = (ev) => window.bridgeLog.push(ev.data);
  frame.contentWindow.postMessage(
    { type: "t3.bridge.init", version: 1, surfaceId: "${SURFACE_ID}", features: ["surface.maximize", "surface.resize"] },
    "*",
    [channel.port2]
  );
}
frame.addEventListener("load", init);
window.addEventListener("message", (ev) => {
  if (ev.source === frame.contentWindow && ev.data && ev.data.type === "t3.bridge.hello") init();
});
</script>`;
}

async function startGateway(endpoint, legacy) {
  const upstream = endpoint.origin;
  const server = http.createServer((req, res) => {
    const origin = "http://127.0.0.1:" + server.address().port;
    const root = origin + PREFIX + token + "/";
    const rawPath = req.url.split("?", 1)[0];
    const search = req.url.slice(rawPath.length);
    if (rawPath === "/favicon.ico") {
      res.writeHead(204);
      res.end();
      return;
    }
    if (rawPath === "/host") {
      res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
      res.end(hostPage(new URL(req.url, origin).searchParams.get("card")));
      return;
    }
    const entry = { method: req.method, path: rawPath, status: 0 };
    gatewayLog.push(entry);
    const finish = (status, headers, body) => {
      entry.status = status;
      res.writeHead(status, headers);
      res.end(body);
    };
    if (!pluginRelativePath(rawPath) || !rawPath.startsWith(PREFIX + token + "/")) return finish(400, {});
    const headers = gatewayHeaders(root, legacy);
    if (req.method === "OPTIONS") return finish(204, headers);
    const chunks = [];
    let size = 0;
    let tooBig = false;
    req.on("data", (c) => {
      size += c.length;
      if (size > REQUEST_LIMIT) tooBig = true;
      else chunks.push(c);
    });
    req.on("end", () => {
      if (tooBig) return finish(502, headers, "Plugin gateway unavailable");
      const forward = { accept: req.headers.accept || "*/*", "content-type": req.headers["content-type"] || "application/octet-stream" };
      if (!legacy) forward["x-t3-gateway-features"] = "plugin-policy";
      const up = http.request(upstream + rawPath.slice((PREFIX + token).length) + search, { method: req.method, headers: forward }, (ur) => {
        if (ur.statusCode >= 300 && ur.statusCode < 400) {
          ur.resume();
          return finish(502, headers, "Plugin redirects are not supported");
        }
        const out = [];
        let n = 0;
        ur.on("data", (c) => {
          n += c.length;
          out.push(c);
        });
        ur.on("end", () => {
          if (n > RESPONSE_LIMIT) return finish(502, headers, "Plugin gateway unavailable");
          const policy = legacy ? undefined : pluginPolicy(ur.headers["t3-content-security-policy"]);
          if (policy === null) return finish(502, headers, "Plugin Content-Security-Policy is too long");
          const out2 = { ...headers, "content-type": ur.headers["content-type"] || "application/octet-stream" };
          if (policy !== undefined) out2["content-security-policy"] = headers["content-security-policy"] + ", " + policy;
          finish(ur.statusCode, out2, Buffer.concat(out));
        });
      });
      up.on("error", () => finish(502, headers, "Plugin gateway unavailable"));
      if (req.method !== "GET" && req.method !== "HEAD") up.write(Buffer.concat(chunks));
      up.end();
    });
  });
  // A socket is relayed with the handshake a server-side client sends:
  // no Origin, no cookies.
  server.on("upgrade", (req, socket) => {
    const rawPath = req.url.split("?", 1)[0];
    const search = req.url.slice(rawPath.length);
    gatewayLog.push({ method: "WS", path: rawPath, status: 101 });
    if (!pluginRelativePath(rawPath) || !rawPath.startsWith(PREFIX + token + "/")) return socket.destroy();
    const up = net.connect(Number(endpoint.port), endpoint.hostname, () => {
      up.write(
        `GET ${rawPath.slice((PREFIX + token).length)}${search} HTTP/1.1\r\n` +
          `Host: ${endpoint.host}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n` +
          (legacy ? "" : "x-t3-gateway-features: plugin-policy\r\n") +
          `Sec-WebSocket-Key: ${req.headers["sec-websocket-key"]}\r\nSec-WebSocket-Version: 13\r\n\r\n`
      );
      up.pipe(socket);
      socket.pipe(up);
    });
    up.on("error", () => socket.destroy());
    socket.on("error", () => up.destroy());
  });
  await listenLoopback(server);
  return server;
}

// One request over the plugin socket, as T3's server sends it.
function pluginRequest(socketURL, frame) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(socketURL);
    const timer = setTimeout(() => reject(new Error("no answer from the plugin socket")), 10000);
    ws.onopen = () => ws.send(JSON.stringify(frame));
    ws.onmessage = (ev) => {
      clearTimeout(timer);
      ws.close();
      resolve(JSON.parse(String(ev.data)));
    };
    ws.onerror = () => {
      clearTimeout(timer);
      reject(new Error("plugin socket failed"));
    };
  });
}

const filler = "Filler prose so the page is taller than the window. ".repeat(14);
const markdown = [
  "# T3 journey",
  "",
  "See [the other note](other%20note.md#part), [a table](table.csv) and [a site](https://example.invalid/page).",
  "",
  "- [ ] first task",
  "- [ ] second task",
  "",
  "![blue](pic.png)",
  "",
  "![drawing](evil.svg)",
  "",
  "<script>window.pwned = 1</script><img src=\"x\" onerror=\"window.pwned = 2\">",
  "",
  "Inline math $x^2 + y^2$.",
  "",
  "```mermaid",
  "graph TD",
  "  A --> B",
  "```",
  "",
  ...["Alpha", "Beta", "Gamma", "Delta"].flatMap((s) => ["## " + s, "", filler, "", filler, ""]),
  "## Last",
  "",
  "The end.",
  "",
].join("\n");

// A 2×2 blue PNG.
function pngChunk(type, data) {
  const body = Buffer.concat([Buffer.from(type), data]);
  const out = Buffer.alloc(body.length + 8);
  out.writeUInt32BE(data.length, 0);
  body.copy(out, 4);
  out.writeUInt32BE(zlib.crc32(body) >>> 0, body.length + 4);
  return out;
}
const pngHeader = Buffer.from([0, 0, 0, 2, 0, 0, 0, 2, 8, 2, 0, 0, 0]); // 2×2, 8-bit RGB
const pngRows = Buffer.from([0, 0, 0, 255, 0, 0, 255, 0, 0, 0, 255, 0, 0, 255]); // filter byte, then two blue pixels, twice
const png = Buffer.concat([
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
  pngChunk("IHDR", pngHeader),
  pngChunk("IDAT", zlib.deflateSync(pngRows)),
  pngChunk("IEND", Buffer.alloc(0)),
]);

(async () => {
  const base = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "vellum-t3-journey-")));
  // A folder name with a space: the gateway refuses such a path, so the
  // page must never put one in a URL.
  const dir = path.join(base, "my notes");
  fs.mkdirSync(dir);
  const doc = path.join(dir, "journey.md");
  const other = path.join(dir, "other note.md");
  fs.writeFileSync(doc, markdown);
  fs.writeFileSync(other, "# Other note\n\n## Part\n\nThe other body.\n");
  fs.writeFileSync(path.join(dir, "table.csv"), "a,b\n");
  fs.writeFileSync(path.join(dir, "pic.png"), png);
  fs.writeFileSync(
    path.join(dir, "evil.svg"),
    '<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="4" height="4" fill="red"/><script>parent.postMessage("svg-ran","*")</script></svg>'
  );

  // The viewer advertises itself in a folder of this run's, never in the
  // one a real T3 Code reads. HOME is that folder too, so the
  // served-folder list is not the user's.
  const home = path.join(base, "home");
  fs.mkdirSync(home);
  const opener = captureBrowserOpen(path.join(base, "opener"));
  const env = isolatedEnv({
    HOME: home,
    XDG_DATA_HOME: path.join(home, "data"),
    ...opener.env,
  });
  const viewPort = await freePort();
  const viewOrigin = "http://127.0.0.1:" + viewPort;
  const t3Port = await freePort();
  const server = spawn(
    process.env.VELLUM_BINARY || "./vellum",
    ["serve-view", "--addr", "127.0.0.1:" + viewPort, "--t3-addr", "127.0.0.1:" + t3Port],
    { stdio: "inherit", env }
  );
  const exited = new Promise((resolve) => server.once("exit", resolve));
  const manifest = path.join(home, "data", "t3code", "plugins", `github.com+marcelocantos+vellum+${t3Port}.json`);
  let gw;
  let legacyGw;
  try {
    for (let attempt = 0; !fs.existsSync(manifest); attempt++) {
      if (attempt >= 50) throw new Error("no discovery file while the viewer runs");
      await new Promise((r) => setTimeout(r, 100));
    }
    const { endpoint, name } = readPluginEndpoint(manifest);
    if (endpoint.origin !== "http://127.0.0.1:" + t3Port) throw new Error("discovery points outside the isolated listener");
    check(/^\/t3\/[0-9a-f]{64}$/.test(endpoint.pathname), "discovery must name the authenticated plugin endpoint");
    const probeResponse = await fetch(endpoint, {
      headers: { accept: "application/json" },
      redirect: "manual",
      signal: AbortSignal.timeout(2000),
    });
    if (probeResponse.status !== 200 || !/^application\/json\s*(;|$)/i.test(probeResponse.headers.get("content-type"))) {
      throw new Error("T3 would refuse the probe response");
    }
    const body = await probeResponse.text();
    if (Buffer.byteLength(body) > 48 * 1024) throw new Error("T3 would refuse an oversized probe response");
    const probe = JSON.parse(body);
    if (probe.protocol !== 1 || probe.id !== PLUGIN_ID || probe.name !== name) throw new Error("T3 probe identity mismatch");
    check(probe.scopes.join() === "links", "probe did not declare links");
    check(probe.links[0].click === "activate" && probe.links[0].hover === false, "probe did not declare click-only activation");
    const pluginSocket = endpoint.href.replace(/^http:/, "ws:");
    gw = await startGateway(endpoint, false);
    legacyGw = await startGateway(endpoint, true);
    const gateway = "http://127.0.0.1:" + gw.address().port;
    const legacyGateway = "http://127.0.0.1:" + legacyGw.address().port;
    const root = gateway + PREFIX + token + "/";
    const legacyRoot = legacyGateway + PREFIX + token + "/";

    // Nothing is served before T3 relays the user's link.
    const docToken = Buffer.from(doc).toString("base64url");
    check((await fetch(root + "d/" + docToken)).status === 403, "the document is served before any link request");
    // A dial of /t3 without the secret is not the client the viewer advertised.
    await new Promise((resolve) => {
      let done = false;
      const finish = () => {
        if (!done) {
          done = true;
          resolve();
        }
      };
      const ws = new WebSocket("ws://127.0.0.1:" + t3Port + "/t3");
      const timer = setTimeout(() => {
        try { ws.close(); } catch (e) {}
        finish();
      }, 1500);
      ws.onopen = () => ws.send(JSON.stringify({ type: "surface", requestId: "x", scope: "link", linkId: "markdown", url: doc }));
      ws.onmessage = () => {
        clearTimeout(timer);
        try { ws.close(); } catch (e) {}
        finish();
      };
      ws.onerror = () => {
        clearTimeout(timer);
        finish();
      };
      ws.onclose = () => {
        clearTimeout(timer);
        finish();
      };
    });
    check((await fetch(root + "d/" + docToken)).status === 403, "an unauthenticated socket granted the folder");
    // A click from another machine is declined, which is T3's cue to ask
    // for the card.
    const click = await pluginRequest(pluginSocket, { type: "activate", requestId: "r0", scope: "link", linkId: "markdown", url: doc, client: { local: false } });
    check(click.ok === true && click.activate && click.activate.handled === false, "activate from elsewhere: " + JSON.stringify(click));
    check((await fetch(root + "d/" + docToken)).status === 403, "an activate request made the T3 listener serve the document");
    const answer = await pluginRequest(pluginSocket, { type: "surface", requestId: "r1", scope: "link", linkId: "markdown", url: doc });
    check(answer.ok === true && answer.web && pluginRelativePath(answer.web.path), "link request: " + JSON.stringify(answer));
    const cardPath = answer.web.path;

    for (const [name, opts] of [["chromium", { channel: "chrome" }], ["firefox", {}]]) {
      fs.writeFileSync(doc, markdown);
      const browser = await pw[name].launch({ headless: true, ...opts });
      try {
        if (name === "chromium") {
          const localDir = path.join(base, "local notes");
          const localDoc = path.join(localDir, "local.md");
          fs.mkdirSync(localDir);
          fs.writeFileSync(localDoc, "# Local T3 activation\n");
          const localURL = viewOrigin + pathToFileURL(localDoc).pathname;
          check((await fetch(localURL)).status === 403, "local document was served before activation");
          const local = await pluginRequest(pluginSocket, { type: "activate", requestId: "local", scope: "link", linkId: "markdown", url: localDoc, client: { local: true } });
          check(local.ok && local.activate?.handled, "local T3 click did not call the platform opener");
          const args = fs.readFileSync(opener.argsFile, "utf8").trim().split("\n");
          const launch = new URL(args[0]);
          const code = launch.searchParams.get("open");
          check(args.length === 1 && /^[0-9a-f]{64}$/.test(code || ""), "local opener did not receive a single exchange URL");
          check(!args[0].includes(await readOpenToken(home)) && !args[0].includes(endpoint.pathname.split("/").pop()),
            "local T3 opener received a listener credential");
          const localPage = await browser.newPage();
          const response = await localPage.goto(launch.href);
          check(response.status() === 200 && localPage.url() === localURL &&
            await localPage.locator(".vellum-article h1").textContent() === "Local T3 activation",
          "local T3 opener did not open the document and clear the code");
          const freshPage = await browser.newPage();
          await freshPage.goto(launch.href);
          check(!(await freshPage.context().cookies(localURL)).some((cookie) => cookie.name === "vellum_open"),
            "a second browser redeemed the spent T3 open code");
          await freshPage.close();
          await localPage.close();
        }
        const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
        page.on("pageerror", (e) => failures.push(`${name}: page error ${e.message}`));
        const blocked = [];
        page.on("console", (m) => {
          if (/Content Security Policy|Content-Security-Policy/i.test(m.text())) blocked.push(m.text());
        });
        await page.goto(gateway + "/host?card=" + encodeURIComponent(cardPath));
        const frame = () => page.frames().find((f) => f.url().startsWith(root));
        const waitFrame = async (what) => {
          for (let i = 0; i < 100; i++) {
            const f = frame();
            if (f && (await f.evaluate(what).catch(() => false))) return f;
            await page.waitForTimeout(100);
          }
          throw new Error(`${name}: frame never satisfied ${what}`);
        };
        let f = await waitFrame(() => Boolean(document.querySelector(".vellum-toc-nav a")));

        // The page: its own styles and script ran, in embedded form.
        check((await f.locator(".vellum-article h1").innerText()) === "T3 journey", `${name}: the document is not shown`);
        check((await f.locator(".vellum-toolbar").evaluate((e) => getComputedStyle(e).display)) === "flex", `${name}: the page has no styles`);
        check((await f.locator(".vellum-docname").innerText()) === "journey.md", `${name}: the bar does not name the file`);
        for (const gone of [".vellum-home", '[data-vellum="pdf"]', '[data-vellum="clipboard"]', '[data-vellum="reveal"]']) {
          check((await f.locator(gone).count()) === 0, `${name}: embedded page offers ${gone}`);
        }
        check((await f.locator('[data-vellum="edit"]').count()) === 1, `${name}: embedded page has no edit button`);

        // What the document carries does not run. Nor would markup that
        // got past the sanitiser: the page's own policy refuses inline
        // script without its nonce, although the gateway's allows it.
        check((await f.evaluate(() => window.pwned)) === undefined, `${name}: the document's script ran`);
        const injected = await f.evaluate(async () => {
          const div = document.createElement("div");
          div.innerHTML = '<img src="data:image/png;base64,AA" onerror="window.injected = 1">';
          document.body.appendChild(div);
          await new Promise((r) => setTimeout(r, 300));
          return window.injected;
        });
        check(injected === undefined, `${name}: markup without the nonce ran script in the embedded page`);

        // Image, math and diagram arrive through the gateway.
        await f.locator(".vellum-article img[alt=blue]").scrollIntoViewIfNeeded();
        await waitFrame(() => {
          const img = document.querySelector(".vellum-article img[alt=blue]");
          return img && img.complete && img.naturalWidth === 2;
        }).catch(() => failures.push(`${name}: the image did not load`));
        // An SVG file shows as an image behind a gateway that enforces the
        // plugin's policy.
        await waitFrame(() => {
          const img = document.querySelector(".vellum-article img[alt=drawing]");
          return img && img.complete && img.naturalWidth === 4;
        }).catch(() => failures.push(`${name}: the SVG image did not load`));
        await waitFrame(() => Boolean(document.querySelector(".vellum-article .katex"))).catch(() => failures.push(`${name}: math was not rendered`));
        await f.locator(".vellum-deferred-mermaid, .mermaid-svg").first().scrollIntoViewIfNeeded();
        await waitFrame(() => Boolean(document.querySelector(".vellum-article svg[id^=mmd-]"))).catch(() => failures.push(`${name}: the diagram was not rendered`));
        const katexFont = await f.evaluate(async () => {
          await document.fonts.ready;
          return [...document.fonts].some((face) => /KaTeX/.test(face.family) && face.status === "loaded");
        });
        check(katexFont, `${name}: no KaTeX font loaded through the gateway`);

        // The bridge: the card asks for the whole window.
        await page.waitForFunction(() => window.bridgeLog.some((m) => m.type === "surface.update" && m.maximized === true));
        const asked = await page.evaluate(() => window.bridgeLog);
        check(asked.every((m) => m.surfaceId === "link:markdown"), `${name}: bridge messages name another surface: ${JSON.stringify(asked)}`);
        // Where the host cannot maximize it (a hover card), the card asks
        // for the widest size T3 allows, not only the tallest.
        check(
          asked.some((m) => m.type === "surface.update" && m.size && m.size.width === 800 && m.size.height === 900),
          `${name}: the card did not ask for 800x900: ${JSON.stringify(asked)}`,
        );

        // A link that leaves the document, and one to a file that is not
        // Markdown, keep the reader on the page.
        const before = f.url();
        await f.locator('.vellum-article a:has-text("a site")').click();
        await page.waitForTimeout(300);
        check(frame() && frame().url() === before, `${name}: a link to another site navigated the card`);
        check(/outside the document/.test(await f.locator("#vellum-status").innerText()), `${name}: no note for the outside link`);
        await f.locator('.vellum-article a:has-text("a table")').click();
        await page.waitForTimeout(300);
        check(frame() && frame().url() === before, `${name}: a link to a non-Markdown file navigated the card`);

        // A task: ticking it edits the file (stamp in the query).
        await f.locator('.vellum-article input[type=checkbox]').nth(1).click();
        await f.locator('[data-vellum="consent-session"]').click();
        for (let i = 0; i < 50 && !fs.readFileSync(doc, "utf8").includes("- [x] second task"); i++) await page.waitForTimeout(100);
        check(fs.readFileSync(doc, "utf8").includes("- [x] second task"), `${name}: ticking a task did not change the file`);
        check(fs.readFileSync(doc, "utf8").includes("- [ ] first task"), `${name}: ticking the second task changed the first`);

        // A change on disk reloads the page where the reader was.
        await page.waitForTimeout(1500);
        f = frame();
        await f.evaluate(() => {
          const h = [...document.querySelectorAll(".vellum-article h2")].find((e) => e.textContent.trim() === "Gamma");
          const pane = document.getElementById("vellum-scroll");
          pane.scrollTop += h.getBoundingClientRect().top - pane.getBoundingClientRect().top - 4;
        });
        await page.waitForTimeout(300);
        fs.writeFileSync(doc, fs.readFileSync(doc, "utf8").replace("The end.", "The end, rewritten."));
        f = await waitFrame(() => /rewritten/.test(document.querySelector(".vellum-article").textContent));
        await page.waitForTimeout(500);
        const gammaTop = await f.evaluate(() => {
          const h = [...document.querySelectorAll(".vellum-article h2")].find((e) => e.textContent.trim() === "Gamma");
          return Math.round(h.getBoundingClientRect().top - document.getElementById("vellum-scroll").getBoundingClientRect().top);
        });
        check(Math.abs(gammaTop) < 80, `${name}: after a reload the page is not where the reader was (Gamma at ${gammaTop}px)`);

        // The editor loads through the gateway and saves (1 MiB limit,
        // PUT, stamp in the query); a conflict is seen and overwritten.
        await f.locator('[data-vellum="edit"]').click();
        await f.locator("#vellum-editor .cm-content").waitFor();
        await f.locator("#vellum-editor .cm-content").click();
        await page.keyboard.press(process.platform === "darwin" ? "Meta+End" : "Control+End");
        await page.keyboard.type("\nTyped in T3.\n");
        await f.locator('[data-vellum="ed-save"]').click();
        for (let i = 0; i < 50 && !fs.readFileSync(doc, "utf8").includes("Typed in T3."); i++) await page.waitForTimeout(100);
        check(fs.readFileSync(doc, "utf8").includes("Typed in T3."), `${name}: the editor did not save`);
        await f.locator("#vellum-editor .cm-content").click();
        await page.keyboard.press(process.platform === "darwin" ? "Meta+End" : "Control+End");
        await page.keyboard.type("More.\n");
        fs.writeFileSync(doc, fs.readFileSync(doc, "utf8") + "\nWritten by someone else.\n");
        await f.locator(".vellum-editor-banner:not([hidden])").waitFor();
        check(/changed on disk/.test(await f.locator(".vellum-editor-banner").innerText()), `${name}: no conflict banner`);
        await f.locator('.vellum-editor-banner button:has-text("Overwrite")').click();
        for (let i = 0; i < 50 && !fs.readFileSync(doc, "utf8").includes("More."); i++) await page.waitForTimeout(100);
        const saved = fs.readFileSync(doc, "utf8");
        check(saved.includes("More.") && !saved.includes("someone else"), `${name}: overwrite after a conflict did not save the editor's text`);
        await f.locator('[data-vellum="ed-close"]').click();

        // Closing the editor reloads the page to show what was saved.
        // Wait for that page, not the one about to be replaced.
        f = await waitFrame(() => /More\./.test(document.querySelector(".vellum-article").textContent) && Boolean(document.querySelector(".vellum-toc-nav a")));
        await page.waitForTimeout(500);

        // A link to another document opens it in the card.
        f = await waitFrame(() => Boolean(document.querySelector('.vellum-article a[href^="../d/"]')));
        await f.locator('.vellum-article a:has-text("the other note")').click();
        f = await waitFrame(() => document.querySelector(".vellum-article h1") && document.querySelector(".vellum-article h1").textContent === "Other note");
        check(f.url().startsWith(root + "d/") && f.url().endsWith("#part"), `${name}: the linked document's URL is ${f.url()}`);

        // The frame navigated to the SVG file gets the file, and under
        // the plugin's policy nothing in it runs.
        const svgToken = Buffer.from(path.join(dir, "evil.svg")).toString("base64url");
        let svgRan = false;
        await page.exposeFunction("noteSvg", () => (svgRan = true));
        await page.evaluate(() => window.addEventListener("message", (ev) => ev.data === "svg-ran" && window.noteSvg()));
        check((await fetch(root + "f/" + svgToken)).status === 200, `${name}: the SVG file is not served through the gateway`);
        await page.evaluate((src) => (document.getElementById("card").src = src), root + "f/" + svgToken);
        await page.waitForTimeout(600);
        check(!svgRan, `${name}: an SVG file's script ran in the card`);
        // A gateway that enforces no plugin policy is refused the file.
        check((await fetch(legacyRoot + "f/" + svgToken)).status === 415, `${name}: the SVG file is served through a gateway that would let it run`);

        // The one refusal expected is the inline handler injected above.
        const needed = blocked.filter((m) => !/inline|event handler|script-src-attr/i.test(m));
        check(needed.length === 0, `${name}: a policy blocked something the page needs: ${needed.join(" | ")}`);

        // Through a gateway that ignores the plugin's policy header, the
        // page still shows and still refuses script it did not write: the
        // rule is also in the page.
        const old = await browser.newPage({ viewport: { width: 1280, height: 800 } });
        await old.goto(legacyGateway + "/host?card=" + encodeURIComponent(cardPath));
        let lf = null;
        for (let i = 0; i < 100 && !lf; i++) {
          const c = old.frames().find((x) => x.url().startsWith(legacyRoot));
          if (c && (await c.evaluate(() => Boolean(document.querySelector(".vellum-toc-nav a"))).catch(() => false))) lf = c;
          else await old.waitForTimeout(100);
        }
        check(Boolean(lf), `${name}: the page does not load through a gateway without the policy header`);
        if (lf) {
          const ran = await lf.evaluate(async () => {
            const div = document.createElement("div");
            div.innerHTML = '<img src="data:image/png;base64,AA" onerror="window.injected = 1">';
            document.body.appendChild(div);
            await new Promise((r) => setTimeout(r, 300));
            return window.injected;
          });
          check(ran === undefined, `${name}: without the gateway's help, markup without the nonce ran script`);
        }
        await old.close();
      } finally {
        await browser.close();
      }
    }

    // Everything the pages asked for was a path the gateway relays, and
    // nothing came back as a gateway failure.
    const refused = gatewayLog.filter((e) => e.status === 400);
    check(refused.length === 0, "the page used paths T3's gateway refuses: " + refused.map((e) => e.path).join(", "));
    const failed = gatewayLog.filter((e) => e.status === 502);
    check(failed.length === 0, "gateway failures: " + failed.map((e) => e.method + " " + e.path).join(", "));
    check(gatewayLog.some((e) => e.method === "WS"), "the page opened no watch socket through the gateway");
    check(gatewayLog.some((e) => e.method === "PUT" && e.status === 200), "no save went through the gateway");

    // More than the gateway's request limit is a failed save, not a
    // truncated file.
    const big = "x".repeat(REQUEST_LIMIT + 1);
    const resp = await fetch(root + "_vellum/edit?path=" + encodeURIComponent(doc) + "&stamp=whatever", { method: "PUT", body: big });
    check(resp.status === 502, "a save over 1 MiB got status " + resp.status);
    check(!fs.readFileSync(doc, "utf8").includes("xxxxxxxxxx"), "a save over 1 MiB reached the file");
  } finally {
    server.kill("SIGTERM");
    await exited;
    gw?.close();
    legacyGw?.close();
    check(!fs.existsSync(manifest), "the discovery file outlived the viewer");
    fs.rmSync(base, { recursive: true, force: true });
  }
  if (failures.length) {
    console.log("FAIL:\n  " + failures.join("\n  "));
    process.exit(1);
  }
  console.log("PASS: chrome and firefox through a T3-rules gateway: discovery, link request, page, image, math, diagram, bridge, links, task, reload in place, editor save and conflict, document links, no script from documents or SVG, no refused path");
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
