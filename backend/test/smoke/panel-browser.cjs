const pw = require("playwright");
const net = require("node:net");
const { once } = require("node:events");
const assert = require("node:assert/strict");
const [engine, url, a, ta, b, tb, run, stage, clonePort, extra, cloneExtra, kk, ik, port1, port2, exitURL, exitA, exitB] =
  process.argv.slice(2);
const fa = run === "2";
async function echo(c, msg) {
  c.write(msg);
  const [buf] = await once(c, "data", { signal: AbortSignal.timeout(6000) });
  assert.equal(buf.toString(), msg);
}
async function main() {
  const browser = await pw[engine].launch({ headless: true });
  const context = await browser.newContext({
    viewport: { width: [0, 1440, 360, 768][+run], height: 850 },
  });
  const page = await context.newPage();
  page.setDefaultTimeout(7500);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("dialog", (d) => d.accept());
  const sockets = [];
  try {
    await page.addInitScript(
      (v) => localStorage.setItem("marmot.locale", v),
      fa ? "fa" : "en",
    );
    await page.goto(url + "/tunnels");
    await page
      .locator("[autocomplete=username]")
      .fill(stage === "viewer" ? "viewer1" : "root");
    await page
      .locator("[type=password]")
      .fill(stage === "viewer" ? "R11ViewerPass!23" : "R11OwnerPass!23");
    await page.locator("button[type=submit]").click();
    const card = (id) => page.getByTestId("tunnel-card-" + id);
    const action = (id, en, ir) =>
      card(id).getByRole("button", { name: fa ? ir : en, exact: true });
    if (stage !== "manage") {
      await card("tun-b")
        .getByText(/ready|آماده/i)
        .first()
        .waitFor();
      assert.equal(await card("tun-a").count(), 0);
      assert.equal(await card("tun-a-copy").count(), 0);
      if (stage === "viewer") {
        assert.equal(await page.getByTestId("new-independent").count(), 0);
        assert.equal(await action("tun-b", "Edit", "ویرایش").count(), 0);
      } else {
        const s = net.createConnection(+b, "127.0.0.1");
        sockets.push(s);
        await once(s, "connect");
        await echo(s, "restarted-b");
      }
      assert.deepEqual(errors, []);
      console.log(engine, stage, run, "passed");
      return;
    }
    async function addPeer(tab,id,key,dial) {
      await tab.getByTestId("manage-peers").click();
      await tab.getByTestId("add-peer").click();
      await tab.getByTestId("peer-manual").click();
      const form = tab.locator("form").filter({has:tab.locator('[name=peer-id]')});
      await form.locator('[name=peer-id]').fill(id);
      await form.locator('[name=peer-key]').fill(key);
      if(dial){
        await form.locator('[name=peer-address]').fill('127.0.0.1');
        await form.locator('[name=peer-sources]').fill('127.0.0.2, 127.0.0.3');
        await form.getByTestId('add-endpoint').click();
        await form.locator('[name=peer-transport]').selectOption('tcp');
        await form.locator('[name=peer-ports]').fill(port1+','+port2);
      }
      const result = tab.waitForResponse(r=>r.url().endsWith('/api/v1/peers') && r.request().method()==='POST');
      await form.locator('button[type=submit]').click();
      const response=await result;
      assert.equal(response.status(),201);
      if(dial)assert.deepEqual((await response.json()).sourceIPs,['127.0.0.2','127.0.0.3']);
      await tab.getByTestId("add-peer").waitFor();
      await tab.getByTestId("to-tunnels").click();
      await tab.getByTestId("new-independent").waitFor();
    }
    const remote=await browser.newPage();
    remote.setDefaultTimeout(7500);
    remote.on("pageerror",e=>errors.push(e.message));
    await remote.goto(exitURL+"/tunnels");
    await remote.locator("[autocomplete=username]").fill("root");
    await remote.locator("[type=password]").fill("R11OwnerPass!23");
    await remote.locator("button[type=submit]").click();
    await addPeer(remote,"r11-iran-"+run,ik,false);
    for(const [id,p,q] of [["tun-a",exitA,ta],["tun-b",exitB,tb]]){
      await remote.getByTestId("new-independent").click();
      const dlg=remote.locator("dialog");
      await dlg.locator("[name=memberRole]").selectOption("entry");
      for(const [k,v] of Object.entries({id,port:p,target:q}))await dlg.locator("[name="+k+"]").fill(v);
      await dlg.locator("button[type=submit]").click();
      await remote.getByTestId("tunnel-card-"+id).waitFor();
    }
    await remote.close();
    await addPeer(page,"r11-kharej-"+run,kk,true);
    console.log("both empty panels configured via browser");
    for (const [id, p, q] of [
      ["tun-a", a, ta],
      ["tun-b", b, tb],
    ]) {
      await page.getByTestId("new-independent").click();
      const dlg = page.locator("dialog");
      for (const [k, v] of Object.entries({ id, port: p, target: q })) {
        await dlg.locator("[name=" + k + "]").fill(v);
      }
      await dlg.locator("input[name^=sources-]").fill(id === "tun-a" ? "127.0.0.4، 127.0.0.5" : "127.0.0.6");
      if (id === "tun-a") {
        await dlg
          .getByRole("button", { name: /Add service|افزودن سرویس/ })
          .click();
        await dlg.locator("[name=port1]").fill(p);
        await dlg.locator("[name=target1]").fill(q);
        await dlg.locator("button[type=submit]").click();
        await dlg.getByRole("alert").waitFor();
        await dlg.locator("[name=port1]").fill(extra);
      }
      await dlg.locator("button[type=submit]").click();
      await card(id).waitFor();
      await card(id)
        .getByText(/ready|آماده/i)
        .first()
        .waitFor();
      const sock = net.createConnection(+p, "127.0.0.1");
      sockets.push(sock);
      await once(sock, "connect");
      await echo(sock, id);
    }
    const alt = net.createConnection(+extra, "127.0.0.1");
    sockets.push(alt);
    await once(alt, "connect");
    await echo(alt, "second-service");
    const stale = await page.context().newPage();
    stale.setDefaultTimeout(7500);
    stale.on("pageerror", (e) => errors.push(e.message));
    await stale.goto(url + "/tunnels");
    await stale
      .getByTestId("tunnel-card-tun-a")
      .getByRole("button", { name: /^(Edit|ویرایش)$/ })
      .click();
    const olderForm = stale.getByRole("dialog");
    await olderForm.locator("input[type=text]").fill("Stale name");
    await action("tun-a", "Edit", "ویرایش").click();
    const dlg = page.getByRole("dialog");
    await dlg.locator("input[type=text]").fill("Renamed A");
    await dlg.locator("button[type=submit]").click();
    await card("tun-a").getByText("Renamed A").first().waitFor();
    const conflict = stale.waitForResponse(
      (r) =>
        r.request().method() === "PUT" && r.url().endsWith("/tunnels/tun-a"),
    );
    await olderForm.locator("button[type=submit]").click();
    const denied = await conflict;
    assert.equal(denied.status(), 409);
    assert.ok(denied.request().headers()["if-match"]);
    assert.equal(
      await olderForm.locator("input[type=text]").inputValue(),
      "Stale name",
    );
    await stale.close();
    await action("tun-a", "Edit", "ویرایش").click();
    const quota = dlg.getByLabel(/Quota Bytes|سهمیه/);
    await quota.fill("10485760");
    await dlg.locator("button[type=submit]").click();
    await dlg.waitFor({ state: "hidden" });
    await action("tun-a", "Edit", "ویرایش").click();
    assert.equal(await quota.inputValue(), "10485760");
    await quota.fill("0");
    await dlg.locator("input[name^=weight-]").fill("7");
    await dlg.locator("input[name^=priority-]").fill("2");
    await dlg.getByLabel(/Maximum total|سقف کل/).fill("2");
    await dlg.getByLabel(/Target Active|لاین فعال هدف/).fill("2");
    await dlg.locator("button[type=submit]").click();
    await card("tun-a")
      .getByText(/2\+0 lanes/)
      .first()
      .waitFor();
    await echo(sockets[0], "resized-a");
    await page.reload();
    await card("tun-a").getByText("Renamed A").first().waitFor();
    await action("tun-a", "Edit", "ویرایش").click();
    assert.equal(await quota.inputValue(), "0");
    assert.equal(await dlg.locator("input[name^=weight-]").inputValue(), "7");
    assert.equal(await dlg.locator("input[name^=priority-]").inputValue(), "2");
    await echo(alt, "after-weight-change");
    assert.equal(
      await dlg.getByLabel(/Target Active|لاین فعال هدف/).inputValue(),
      "2",
    );
    await dlg.locator("button[type=submit]").click();
    await dlg.waitFor({state:"hidden"});
    await action("tun-a", "Edit", "ویرایش").click();
    const auto = dlg.getByLabel(/Adapt TCP lanes|تنظیم خودکار/);
    await auto.check();
    await dlg.locator("button[type=submit]").click();
    await dlg.waitFor({state:"hidden"});
    await page.reload();
    await action("tun-a", "Edit", "ویرایش").click();
    assert.equal(await auto.isChecked(),true);
    assert.equal(await dlg.locator("input[name^=sources-]").inputValue(),"127.0.0.4, 127.0.0.5");
    await echo(sockets[0],"adaptive-hot");
    await auto.uncheck();
    await dlg.locator("button[type=submit]").click();
    await dlg.waitFor({state:"hidden"});
    await action("tun-a", "Clone", "تکثیر").click();
    const clones = page.locator("dialog input[name=port]");
    assert.equal(await clones.count(), 2);
    await clones.nth(0).fill(clonePort);
    await clones.nth(1).fill(cloneExtra);
    await page.locator("dialog button[type=submit]").click();
    await card("tun-a-copy").waitFor();
    await action("tun-a-copy", "Delete tun-a-copy", "حذف tun-a-copy").click();
    await card("tun-a-copy").waitFor({ state: "detached" });
    await action("tun-a", "Stop", "توقف").click();
    await action("tun-a", "Start", "شروع").waitFor();
    await echo(sockets[1], "uninterrupted-b");
    await action("tun-a", "Start", "شروع").click();
    await action("tun-a", "Stop", "توقف").waitFor();
    await action("tun-a", "Delete tun-a", "حذف tun-a").click();
    await card("tun-a").waitFor({ state: "detached" });
    await echo(sockets[1], "after-delete");
    assert.deepEqual(errors, []);
    console.log(
      engine,
      run,
      "two services, duplicate rejected, weight and priority persisted, created A/B, echo, stale edit 409, quota reset, live resize, reload, clone, stop/start/delete, B retained",
    );
  } catch (e) {
    console.error(
      (await page.locator("body").innerText()).slice(0, 720),
      errors,
    );
    throw e;
  } finally {
    for (const socket of sockets) socket.destroy();
    await browser.close();
  }
}
main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
