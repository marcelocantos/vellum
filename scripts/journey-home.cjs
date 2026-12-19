// Environment for a journey's serve-view. The served-folder list is
// roots.json in the view cache (os.UserCacheDir()/vellum/view): HOME/
// Library/Caches on macOS, LocalAppData on Windows. A server that
// inherits the caller's environment grants the journey's temp folder
// into the user's list. The home here belongs to this run.
// PUPPETEER_CACHE_DIR stays on the real cache so mmdc can find Chrome.
const os = require("node:os");
const path = require("node:path");
const net = require("node:net");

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

// Wait until serve-view answers HTTP. Journeys that navigate as soon as
// the process is spawned race startup and fail with CONNECTION_REFUSED.
async function waitForHTTP(origin, server) {
  for (let attempt = 0; ; attempt++) {
    try {
      const response = await fetch(origin);
      await response.body.cancel();
      return;
    } catch (e) {
      if (attempt >= 50 || (server && server.exitCode !== null)) throw e;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
  }
}

module.exports = { freePort, isolatedEnv, listenLoopback, waitForHTTP };
