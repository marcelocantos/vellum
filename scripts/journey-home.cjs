// Environment for a journey's serve-view. The served-folder list is
// roots.json in the view cache (os.UserCacheDir()/vellum/view): HOME/
// Library/Caches on macOS, LocalAppData on Windows. A server that
// inherits the caller's environment grants the journey's temp folder
// into the user's list. The home here belongs to this run.
// PUPPETEER_CACHE_DIR stays on the real cache so mmdc can find Chrome.
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const net = require("node:net");
const { fileURLToPath } = require("node:url");

function isolatedEnv({ HOME: home, ...extra }) {
  return Object.assign({}, process.env, {
    HOME: home,
    USERPROFILE: home,
    XDG_CONFIG_HOME: path.join(home, ".config"),
    XDG_CACHE_HOME: path.join(home, ".cache"),
    XDG_DATA_HOME: path.join(home, ".local", "share"),
    APPDATA: path.join(home, "AppData", "Roaming"),
    LOCALAPPDATA: path.join(home, "AppData", "Local"),
    PUPPETEER_CACHE_DIR: process.env.PUPPETEER_CACHE_DIR || path.join(os.homedir(), ".cache", "puppeteer"),
  }, extra);
}

function listenLoopback(server) {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      server.removeListener("error", reject);
      resolve(server.address().port);
    });
  });
}

// serve-view needs the port in its arguments. Release the ephemeral
// listener immediately before the caller starts the viewer.
async function freePort() {
  const listener = net.createServer();
  const port = await listenLoopback(listener);
  await new Promise((resolve, reject) => {
    listener.close((err) => err ? reject(err) : resolve());
  });
  return port;
}

// open-token is the per-launch secret the viewer writes under os.UserCacheDir.
// darwin ignores XDG_CACHE_HOME; the path has to match Go's.
function openTokenFile(home) {
  let base;
  if (process.platform === "darwin") {
    base = path.join(home, "Library", "Caches");
  } else if (process.platform === "win32") {
    base = path.join(home, "AppData", "Local");
  } else {
    base = path.join(home, ".cache");
  }
  return path.join(base, "vellum", "view", "open-token");
}

async function readOpenToken(home) {
  const file = openTokenFile(home);
  const deadline = Date.now() + 10000;
  for (;;) {
    try {
      const token = fs.readFileSync(file, "utf8").trim();
      if (/^[0-9a-f]{64}$/.test(token)) return token;
    } catch (e) {}
    if (Date.now() > deadline) throw new Error("timed out waiting for open token at " + file);
    await new Promise((r) => setTimeout(r, 50));
  }
}

async function withOpenCode(url, token) {
  const target = new URL(url);
  const prepare = new URL("/_vellum/open", target);
  prepare.searchParams.set("path", fileURLToPath("file://" + target.pathname));
  const response = await fetch(prepare, {
    method: "POST",
    headers: { authorization: "Bearer " + token },
    redirect: "error",
  });
  if (!response.ok) throw new Error("could not prepare the browser open: HTTP " + response.status);
  const code = await response.text();
  if (!/^[0-9a-f]{64}$/.test(code)) throw new Error("invalid browser open code");
  target.searchParams.set("open", code);
  return target.href;
}

// Substitute only the platform opener. The viewer and CLI still run
// normally, and Playwright can navigate to what the opener received.
function captureBrowserOpen(dir) {
  fs.mkdirSync(dir);
  const argsFile = path.join(dir, "arguments");
  fs.writeFileSync(path.join(dir, "open"), '#!/bin/sh\nprintf "%s\\n" "$@" > "$VELLUM_TEST_OPENER_ARGS"\n', { mode: 0o700 });
  return {
    argsFile,
    env: {
      PATH: dir + path.delimiter + process.env.PATH,
      VELLUM_TEST_OPENER_ARGS: argsFile,
    },
  };
}

module.exports = { captureBrowserOpen, freePort, isolatedEnv, listenLoopback, openTokenFile, readOpenToken, withOpenCode };
