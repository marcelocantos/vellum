// Environment for a journey's serve-view. The served-folder list is
// roots.json in the view cache (os.UserCacheDir()/vellum/view): HOME/
// Library/Caches on macOS, LocalAppData on Windows. A server that
// inherits the caller's environment grants the journey's temp folder
// into the user's list. The home here belongs to this run.
// PUPPETEER_CACHE_DIR stays on the real cache so mmdc can find Chrome.
const os = require("node:os");
const path = require("node:path");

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

module.exports = { isolatedEnv };
