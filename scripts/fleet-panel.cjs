// Local integration check. Run from repository root with Playwright available.
const { chromium, firefox } = require("playwright");
const { spawn, execFileSync } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const { mkdtempSync, writeFileSync, rmSync } = require("node:fs");
const path = require("node:path");
const { tmpdir } = require("node:os");
const { once } = require("node:events");
const net = require("node:net");

async function main() {
  const dir = mkdtempSync(path.join(tmpdir(), "marmot-panel-"));
  let service;
  try {
    const bin = path.join(
      dir,
      process.platform === "win32" ? "marmot.exe" : "marmot",
    );
    const env = { ...process.env, MARMOT_FLEET_URL: "", GOPROXY: "off" };
    const opts = { cwd: dir, env, windowsHide: true };
    execFileSync("go", ["build", "-o", bin, "./cmd/marmot"], {
      ...opts,
      cwd: "backend",
    });
    const reserve = net.createServer().listen(0, "127.0.0.1");
    await once(reserve, "listening");
    const addr = "127.0.0.1:" + reserve.address().port;
    reserve.close();
    execFileSync(bin, ["keygen", "-out", "local.key"], opts);
    const key = execFileSync(bin, ["keygen", "-out", "remote.key"], opts)
      .toString()
      .trim();
    writeFileSync(
      path.join(dir, "node.toml"),
      `[node]
id="manager"
identity_key_file="local.key"
[api]
listen="${addr}"
data_dir="data"
[[peers]]
id="other-node"
public_key="${key}"
[[tunnels]]
id="batch"
mode="relay"
enabled=false
[[tunnels.members]]
peer_id="other-node"
role="exit"
[[tunnels.services]]
id="old"
kind="port"
bind="127.0.0.1"
port=18081
target_port=18081
protocols=["tcp"]
`,
    );
    const password = randomBytes(24).toString("hex");
    execFileSync(
      bin,
      [
        "admin",
        "create",
        "-config",
        "node.toml",
        "-username",
        "testowner",
        "-role",
        "owner",
      ],
      { ...opts, env: { ...env, MARMOT_ADMIN_PASSWORD: password } },
    );
    service = spawn(bin, ["run", "-config", "node.toml"], {
      ...opts,
      stdio: "ignore",
    });
    const url = "http://" + addr;
    for (let i = 0; i < 100; i++) {
      if (
        await fetch(url + "/readyz")
          .then((r) => r.ok)
          .catch(() => false)
      )
        break;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    for (const [engine, fa] of [
      [chromium, false],
      [firefox, true],
    ]) {
      const browser = await engine.launch({ headless: true });
      try {
        const page = await browser.newPage({
          viewport: { width: fa ? 360 : 1280, height: 850 },
        });
        page.setDefaultTimeout(12000);
        await page.addInitScript(
          (v) => localStorage.setItem("marmot.locale", v),
          fa ? "fa" : "en",
        );
        await page.goto(url + "/tunnels");
        await page.locator("[autocomplete=username]").fill("testowner");
        await page.locator("[type=password]").fill(password);
        await page.locator("button[type=submit]").click();
        await page
          .getByText(fa ? /پایش سرورهای راه دور/ : /Remote server monitoring/)
          .click();
        await page
          .getByText(fa ? "ثبت سرور برای پایش" : "Enroll reporting server", {
            exact: true,
          })
          .click();
        await page
          .getByLabel(fa ? "شناسه سرور" : "Node ID", { exact: true })
          .fill("remote-test");
        await page
          .getByLabel(fa ? "کلید عمومی" : "Public key", { exact: true })
          .fill(key);
        const click = (name) =>
          page.getByRole("button", { name, exact: true }).click();
        await click(fa ? "ثبت" : "Enroll");
        await page.getByText("remote-test", { exact: true }).waitFor();
        await click(fa ? "حذف از پایش" : "Remove from monitoring");
        await click(fa ? "تأیید حذف" : "Confirm removal");
        await page
          .getByText(
            fa ? "هیچ سروری برای پایش ثبت نشده." : "No enrolled servers.",
            { exact: true },
          )
          .waitFor();
        console.log(engine.name(), "enrollment and revocation passed");
        await page
          .getByTestId("tunnel-card-batch")
          .getByRole("button", {
            name: fa ? "افزودن پورت" : "Add ports",
            exact: true,
          })
          .click();
        const mappings = page.getByLabel(
          fa ? "نگاشت پورت‌ها" : "Port mappings",
          { exact: true },
        );
        await mappings.fill("18080-18082");
        await page
          .getByText(
            fa
              ? "پورت و پروتکل تکراری است."
              : "Port and protocol already used.",
            { exact: true },
          )
          .waitFor();
        await mappings.fill(
          fa ? "۱۹۰۰۱-۱۹۰۰۲=۸۰-۸۱" : "18082-18083=127.0.0.1:8080-8081",
        );
        await click(fa ? "بازبینی پورت‌ها" : "Review ports");
        const response = page.waitForResponse(
          (r) =>
            r.url().endsWith("/tunnels/batch/ports") &&
            r.request().method() === "POST",
        );
        await click(fa ? "تأیید افزودن" : "Confirm addition");
        if ((await response).status() !== 200) throw Error("batch failed");
        await page
          .getByText(fa ? "پورت‌ها اضافه شدند." : "Ports added.", {
            exact: true,
          })
          .waitFor();
        const listing = await page.request.get(url + "/api/v1/tunnels");
        const saved = (await listing.json()).tunnels.find(
          (t) => t.id === "batch",
        );
        for (let i = 0; i < 2; i++)
          if (
            !saved.services.some(
              (s) =>
                s.port === (fa ? 19001 : 18082) + i &&
                s.targetPort === (fa ? 80 : 8080) + i,
            )
          )
            throw Error("wrong range offset");
        console.log(engine.name(), "duplicate rejected and two ports appended");
        const kind = fa ? "mixed" : "http_connect";
        const id = fa ? "fa-proxy" : "en-proxy";
        const socket = net.createServer().listen(0, "127.0.0.1");
        await once(socket, "listening");
        const port = socket.address().port;
        socket.close();
        await page.getByTestId("new-independent").click();
        const dialog = page.locator("dialog[open]");
        await dialog.locator("[name=id]").fill(id);
        await dialog.locator("[name=kind]").selectOption(kind);
        await dialog.locator("[name=port]").fill(String(port));
        const created = page.waitForResponse(
          (r) =>
            r.url().endsWith("/tunnels") && r.request().method() === "POST",
        );
        await dialog.locator("button[type=submit]").click();
        const result = await created;
        if (!result.ok()) throw Error(await result.text());
        await page.getByTestId("tunnel-card-" + id).waitFor();
        const config = await page.request.get(url + "/api/v1/tunnels");
        const tunnel = (await config.json()).tunnels.find((t) => t.id === id);
        const inbound = tunnel?.services[0];
        if (
          tunnel?.mode !== "exit" ||
          inbound?.kind !== kind ||
          inbound.bind !== "127.0.0.1" ||
          inbound.port !== port ||
          inbound.targetPort
        )
          throw Error("wrong proxy service");
        const invalid = await fetch("http://127.0.0.1:" + port + "/", {
          signal: AbortSignal.timeout(3000),
        });
        if (invalid.status !== 400) throw Error("unexpected proxy response");
        console.log(engine.name(), kind, "saved and listening on loopback");
      } finally {
        await browser.close();
      }
    }
  } finally {
    if (service && service.exitCode === null && service.signalCode === null) {
      const exited = once(service, "exit");
      service.kill();
      await exited;
    }
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 });
  }
}
main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
