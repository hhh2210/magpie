// Run with Node's test runner and Playwright on the module path; see README.md.
// Tuned for you says where a Claude model's Now comes from when nothing in
// Claude Code's settings sets its window (hhh2210 on GitHub: Fable 5.2 on "auto"
// read "The agent's default" beside a 450K guessed from its compactions,
// where Claude Code ran it at 400K). Claude Code's auto, as Anthropic sets
// it for new sessions or as Claude Code's own when it can't fetch that, is
// named so; a Now read from where the range's compactions were made says
// it is an estimate; one with neither stays "The agent's default". Use on
// a model on auto replaces nothing of the user's. In Chromium and WebKit,
// every language, at a phone's width and a desk's.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const curve = (lo, hi, best) => {
  const pts = [];
  for (let v = lo; v <= hi; v += 10000) pts.push({ value: v, cost: 1e9 + Math.abs(v - best) * 3000, compacts: Math.round(9e6 / v) });
  return pts;
};
const facts = { calls: 4100, streams: 60, compacts: 57, peak: 367000, after: 57000, growth: 1000, rework: 4700, quick: 0.95, pause: 0.045, away: 0.005, hour: 0.9 };
const row = (model, setting, current, best, more = {}) => ({
  knob: "compact", model, setting,
  compact: { model, current, best, window: 1000000, cost: 1.9e9, low: current === best ? 1.9e9 : 1.6e9, curve: curve(110000, 1000000, best), facts, ...more },
});
const state = {
  days: 7,
  agents: [{ agent: "claude", calls: 4300, advice: [
    row("claude-fable-5-2", { auto: 400000, auto_from: "remote" }, 400000, 620000),
    row("claude-opus-5-5", { auto: 400000, auto_from: "own" }, 400000, 400000),
    row("claude-sonnet-5-5", {}, 450000, 450000, { guessed: true }),
    row("claude-haiku-5-5", {}, 1000000, 1000000),
  ] }],
};

function serve(lang) {
  const app = { agents: [{ id: "claude", name: "Claude Code", path: "/test/claude", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(app);
    if (url.pathname === "/api/tune") return json(state);
    if (url.pathname === "/api/context") return json({ days: 7, agents: [], sessions: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 0, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file).catch(() => ""), contentType, status: 200 });
  };
}

const notes = {
  en: ["Claude Code's auto, as Anthropic sets it for new sessions", "Claude Code's auto: its own, as it can't fetch Anthropic's", "The agent's default, estimated from where it compacted", "The agent's default"],
  zh: ["Claude Code 的 auto，Anthropic 为新会话设定的值", "Claude Code 的 auto：拿不到 Anthropic 的设置，用它自带的", "Agent 的默认值，按以往压缩的位置估算", "Agent 的默认值"],
  "zh-TW": ["Claude Code 的 auto，Anthropic 為新工作階段設定的值", "Claude Code 的 auto：拿不到 Anthropic 的設定，用它內建的", "Agent 的預設值，依以往壓縮的位置估算", "Agent 的預設值"],
  ja: ["Claude Code の auto（Anthropic が新しいセッション向けに設定した値）", "Claude Code の auto：Anthropic の設定を取得できないため、組み込みの値", "エージェントの既定値（これまでのコンパクト位置から推定）", "エージェントの既定値"],
  de: ["Auto von Claude Code, wie Anthropic es für neue Sitzungen setzt", "Auto von Claude Code: sein eigener Wert, da es den von Anthropic nicht abrufen kann", "Standard des Agenten, geschätzt danach, wo er kompaktiert hat", "Standard des Agenten"],
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a Claude model on auto says where its Now comes from`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    for (const lang of Object.keys(notes)) for (const [width, height] of [[360, 760], [1100, 760]]) {
      await t.test(`${lang}, ${width}x${height}`, async () => {
        const ctx = await browser.newContext({ viewport: { width, height }, reducedMotion: "reduce" });
        await ctx.addInitScript(() => { try { localStorage.setItem("magpie.usageTab", "context"); } catch {} });
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang));
        await page.goto("http://magpie.test/?view=usage");
        const rows = page.locator(".ctx-tune-row");
        await rows.first().waitFor();
        assert.equal(await rows.count(), 4);
        for (const [i, want] of notes[lang].entries()) {
          assert.equal(await rows.nth(i).locator(".ctx-tune-src").innerText(), want, `row ${i} in ${lang}`);
        }
        assert.match(await rows.nth(0).locator(".ctx-tune-val.now b").innerText(), /400K/);
        // Use on a model on auto puts a window in where none was: it
        // replaces nothing of the user's
        const use = rows.nth(0).locator("button.primary");
        assert.equal(await use.count(), 1);
        assert.equal(await use.getAttribute("data-tt"), null);
        // nothing wider than the page
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "wider than the page");
        await ctx.close();
      });
    }
    assert.deepEqual(errors, []);
  });
}
