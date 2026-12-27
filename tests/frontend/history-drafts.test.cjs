"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const {
  createApp,
  deferRoute,
  jsonResponse,
  revOf,
} = require("./harness.cjs");

// Fake-clock "now" installed by the harness (2023-11-14T22:13:20Z).
const NOW = 1700000000000;

function draftPuts(app) {
  return app.callsTo("PUT", "/api/draft");
}
function draftDeletes(app) {
  return app.callsTo("DELETE", "/api/draft");
}
function tabLabels(app) {
  return [...app.document.querySelectorAll(".doc-tab .doc-tab-label")].map((el) => el.textContent);
}
function historyVersions() {
  return [
    {
      id: "1699996400000000001-aaaaaaaaaaaa",
      time: NOW - 3600000,
      size: 13,
      revision: revOf("<b>uno</b> due"),
      content: "<b>uno</b> due",
    },
    {
      id: "1699910000000000002-bbbbbbbbbbbb",
      time: NOW - 90000000,
      size: 17,
      revision: revOf("vecchia versione"),
      content: "vecchia versione",
    },
  ];
}
function historyModalOpen(app) {
  return !app.document.getElementById("historyModal").classList.contains("hidden");
}

// --------------------------------------------------------------- drafts

test("an untitled draft is sent once after the debounce and not resent unchanged", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());

  app.type("bozza senza titolo");
  await app.advance(2999);
  assert.equal(draftPuts(app).length, 0, "nothing before the ~3s debounce");

  await app.advance(1);
  assert.equal(draftPuts(app).length, 1);
  const sent = draftPuts(app)[0].body;
  assert.match(sent.id, /^[a-z0-9-]{8,64}$/);
  assert.equal(sent.content, "bozza senza titolo");
  assert.equal(sent.path, "");
  // Draft traffic leaves the document protocol alone.
  assert.equal(app.status(), "○ Non salvato");
  assert.equal(app.beforeUnloadBlocked(), true);

  await app.advance(10000);
  assert.equal(draftPuts(app).length, 1, "no timer, no resend");

  // Re-dispatching input with the very same content must not resend either.
  app.type("bozza senza titolo");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1, "unchanged content is not resent");

  app.type("bozza senza titolo!");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 2, "changed content is sent again");
  assert.equal(draftPuts(app)[1].body.id, sent.id, "the tab keeps its stable draft id");
});

test("continuous typing sends a draft by the ten-second maximum", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());

  app.type("a");
  for (let second = 1; second <= 9; second++) {
    await app.advance(1000);
    app.append("a");
  }
  assert.equal(draftPuts(app).length, 0);
  await app.advance(1000);
  assert.equal(draftPuts(app).length, 1, "continuous input cannot postpone the first send past ten seconds");

  for (let second = 0; second < 10; second++) {
    await app.advance(1000);
    app.append("a");
  }
  await app.advance(1000);
  assert.equal(draftPuts(app).length, 2, "continuous input keeps sending at the maximum interval");
});

test("a failed draft PUT retries without another edit", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());
  let attempts = 0;
  app.routes["PUT /api/draft"] = (call) => {
    attempts++;
    if (attempts === 1) return Promise.reject(new Error("offline"));
    if (attempts === 2) return jsonResponse({ success: false }, 503);
    app.draftsStore[call.body.id] = call.body;
    return jsonResponse({ success: true });
  };

  app.type("retry me");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1);
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 2, "network failure retries on its own");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 3, "non-ok response also retries on its own");
  assert.equal(Object.values(app.draftsStore)[0].content, "retry me");
});

test("a 413 draft PUT is not retried until the content changes", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());
  app.routes["PUT /api/draft"] = () => jsonResponse({ error: "payload too large" }, 413);

  app.type("too big");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1);
  await app.advance(9000);
  assert.equal(draftPuts(app).length, 1, "a 413 is permanent for the same content");

  app.type("too big edited");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 2, "changed content is sent again after a 413");
  assert.equal(draftPuts(app)[1].body.content, "too big edited");
});

test("closing a tab cancels its pending draft retry", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());
  app.routes["PUT /api/draft"] = () => jsonResponse({ success: false }, 503);

  app.type("close me");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1);
  app.confirmAnswers.push(true);
  app.document.querySelector(".doc-tab-close").click();
  await app.flush();
  await app.advance(6000);
  assert.equal(draftPuts(app).length, 1, "a closed tab is never retried");
});

test("a late failed draft PUT does not invalidate a newer successful send", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());
  const pending = deferRoute(app, "PUT /api/draft");

  app.type("older");
  await app.advance(3000);
  app.type("newer");
  await app.advance(3000);
  assert.equal(pending.count, 2);

  pending.at(1).resolve(jsonResponse({ success: true }));
  await app.flush();
  pending.at(0).resolve(jsonResponse({ success: false }, 503));
  await app.flush();
  await app.advance(6000);
  assert.equal(pending.count, 2, "the old failure cannot schedule a retry over the newer success");
});

test("returning to the last confirmed content sends it after a newer PUT starts", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());

  app.type("content A");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1);

  const pending = deferRoute(app, "PUT /api/draft");
  app.type("content B");
  await app.advance(3000);
  assert.equal(pending.count, 1);

  app.type("content A");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 3, "content A is resent while B remains in flight");
  assert.equal(draftPuts(app)[2].body.content, "content A");

  pending.at(0).resolve(jsonResponse({ success: true }));
  await app.flush();
});

test("saving during an in-flight draft PUT deletes the draft immediately", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const pending = deferRoute(app, "PUT /api/draft");

  app.append(" draft");
  app.files["/docs/a.md"] = { content: "external", mod_time: 9000 };
  await app.advance(3000);
  assert.equal(pending.count, 1);
  app.files["/docs/a.md"] = { content: "alpha", mod_time: 1000 };
  app.ctrlS();
  await app.flush();
  assert.equal(draftDeletes(app).length, 1, "clear sends DELETE without waiting for the draft PUT");

  pending.at(0).resolve(jsonResponse({ success: true }));
  await app.flush();
});

test("a conflicted titled buffer drafts its path, and a successful save deletes the draft", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.append(" draft");
  // The file changes externally before the autosave: the autosave conflicts
  // and the buffer stays unconfirmed, which is exactly the draft case.
  app.files["/docs/a.md"] = { content: "external", mod_time: 9000 };
  await app.advance(3000);

  assert.equal(draftPuts(app).length, 1);
  const sent = draftPuts(app)[0].body;
  assert.equal(sent.path, "/docs/a.md");
  assert.equal(sent.content, "alpha draft");
  assert.ok(app.draftsStore[sent.id], "draft is on the server");

  // Disk agrees with the baseline again; Ctrl+S now succeeds and cleans up.
  app.files["/docs/a.md"] = { content: "alpha", mod_time: 1000 };
  app.ctrlS();
  await app.flush();
  assert.equal(app.status(), "● Salvato");
  assert.equal(draftDeletes(app).length, 1);
  assert.equal(draftDeletes(app)[0].query.id, sent.id);
  assert.equal(app.draftsStore[sent.id], undefined);
});

test("discarding a dirty untitled tab deletes its draft", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());

  app.type("da buttare");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1);
  const id = draftPuts(app)[0].body.id;

  app.confirmAnswers.push(true);
  app.document.querySelector(".doc-tab-close").click();
  await app.flush();
  assert.equal(draftDeletes(app).length, 1);
  assert.equal(draftDeletes(app)[0].query.id, id);
  assert.equal(app.value(), "");
});

// --------------------------------------------------------------- recovery

test("recovering a draft persists a new owned copy before retiring the original", async (t) => {
  const app = await createApp({ drafts: [{ id: "recovered-123", title: "Appunti", path: "/docs/a.md", content: "testo recuperato", updated: 42 }] });
  t.after(() => app.close());
  assert.equal(app.document.getElementById("draftRecoveryBar").classList.contains("hidden"), false);
  assert.equal(app.document.getElementById("draftRecoveryText").textContent, "Trovate 1 bozze non salvate dall'ultima sessione");
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(app.document.getElementById("draftRecoveryBar").classList.contains("hidden"), true);
  assert.deepEqual(tabLabels(app), ["a.md", "Bozza recuperata – Appunti"]);
  assert.equal(app.files["/docs/a.md"].content, "alpha");
  assert.equal(app.saveCalls().length, 0);
  assert.equal(app.value(), "testo recuperato");
  assert.equal(app.pathLabel(), "Senza titolo");
  assert.equal(app.beforeUnloadBlocked(), true);
  const copied = draftPuts(app)[0].body;
  assert.notEqual(copied.id, "recovered-123");
  assert.equal(copied.content, "testo recuperato");
  assert.equal(app.draftsStore["recovered-123"], undefined);
  assert.equal(app.draftsStore[copied.id].content, "testo recuperato");
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 1, "recovery copy is not resent unchanged");
  app.confirmAnswers.push(true);
  app.document.querySelectorAll(".doc-tab-close")[1].click();
  await app.flush();
  assert.equal(app.draftsStore[copied.id], undefined);
  assert.ok(Number(draftDeletes(app).at(-1).query.seq) > copied.seq);
});

test("recovering several drafts makes independent owned copies", async (t) => {
  const app = await createApp({ drafts: [
    { id: "rec-first-1111", title: "Prima", path: "", content: "primo testo", updated: 1 },
    { id: "rec-second-22", title: "Seconda", path: "", content: "secondo testo", updated: 2 },
  ] });
  t.after(() => app.close());
  app.click("btnDraftRecover");
  await app.flush();
  assert.deepEqual(tabLabels(app), ["a.md", "Bozza recuperata – Seconda", "Bozza recuperata – Prima"]);
  const ids = draftPuts(app).map((c) => c.body.id);
  assert.equal(new Set(ids).size, 2);
  assert.ok(ids.every((id) => id !== "rec-first-1111" && id !== "rec-second-22"));
  assert.equal(Object.keys(app.draftsStore).length, 2);
  assert.deepEqual(ids.map((id) => app.draftsStore[id].content).sort(), ["primo testo", "secondo testo"]);
  assert.equal(app.draftsStore["rec-first-1111"], undefined);
  assert.equal(app.draftsStore["rec-second-22"], undefined);
  await app.advance(3000);
  assert.equal(draftPuts(app).length, 2, "unchanged independent copies are not resent");
});

test("an empty recovered draft has its own copy until closed", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-empty-333", title: "Vuoto", path: "", content: "", updated: 5 }] });
  t.after(() => app.close());
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(app.value(), "");
  assert.equal(app.beforeUnloadBlocked(), true);
  const id = draftPuts(app)[0].body.id;
  await app.advance(10000);
  assert.equal(app.draftsStore[id].content, "");
  app.confirmAnswers.push(true);
  app.document.querySelectorAll(".doc-tab-close")[1].click();
  await app.flush();
  assert.equal(app.draftsStore[id], undefined);
});

test("saving a recovered tab leaves no orphan draft", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-saved-444", title: "Salvare", path: "", content: "da salvare", updated: 7 }] });
  t.after(() => app.close());
  app.click("btnDraftRecover");
  await app.flush();
  app.click("docTitleBtn");
  await app.flush();
  const input = app.document.getElementById("fsFileNameInput");
  input.value = "recuperato.md";
  input.dispatchEvent(new app.win.Event("input", { bubbles: true }));
  app.click("btnFsConfirm");
  await app.flush();
  assert.equal(app.pathLabel(), "/docs/recuperato.md");
  assert.equal(app.beforeUnloadBlocked(), false);
  assert.deepEqual(Object.keys(app.draftsStore), []);
});

test("two windows recover independent drafts from a shared store", async (t) => {
  const store = Object.create(null), order = Object.create(null);
  store["shared-draft-1"] = { id: "shared-draft-1", title: "Draft", path: "", content: "original", updated: 42 };
  const first = await createApp({ sharedDraftsStore: store, sharedDraftOrder: order });
  const second = await createApp({ sharedDraftsStore: store, sharedDraftOrder: order });
  t.after(async () => { await first.close(); await second.close(); });
  first.click("btnDraftRecover");
  await first.flush();
  second.click("btnDraftRecover");
  await second.flush();
  const id1 = draftPuts(first)[0].body.id, id2 = draftPuts(second)[0].body.id;
  assert.notEqual(id1, id2);
  first.type("edited in first");
  await first.advance(3000);
  assert.equal(store[id1].content, "edited in first");
  second.confirmAnswers.push(true);
  second.document.querySelectorAll(".doc-tab-close")[1].click();
  await second.flush();
  assert.equal(store[id2], undefined);
  assert.equal(store[id1].content, "edited in first");
  const writes = draftPuts(first).map((c) => c.body.seq);
  const releaseSeq = Number(draftDeletes(first)[0].query.seq);
  assert.ok(releaseSeq > writes[0], "source release follows the confirmed copy");
  assert.ok(writes[1] > releaseSeq, "later draft writes retain sequence ordering");
});

test("failed recovery PUT preserves the original and retries the same new id", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-failure-1", title: "Retry", path: "", content: "safe", updated: 1 }] });
  t.after(() => app.close());
  const save = app.routes["PUT /api/draft"];
  let first = true;
  app.routes["PUT /api/draft"] = (call) => {
    if (first) { first = false; return jsonResponse({ success: false }, 503); }
    return save(call);
  };
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(app.draftsStore["rec-failure-1"].content, "safe");
  assert.equal(draftDeletes(app).length, 0);
  assert.equal(app.document.getElementById("draftRecoveryBar").classList.contains("hidden"), false);
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(app.value(), "safe");
  assert.equal(draftPuts(app)[0].body.id, draftPuts(app)[1].body.id);
  assert.ok(draftPuts(app)[1].body.seq > draftPuts(app)[0].body.seq);
});

test("a lost recovery PUT response reuses its id and leaves no orphan after save", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-lost-111", title: "Draft", path: "", content: "safe", updated: 1 }] });
  t.after(() => app.close());
  const save = app.routes["PUT /api/draft"];
  let fail = true;
  app.routes["PUT /api/draft"] = (call) => {
    const result = save(call);
    if (fail) { fail = false; return Promise.reject(new Error("response lost")); }
    return result;
  };
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(Object.keys(app.draftsStore).length, 2);
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(draftPuts(app)[0].body.id, draftPuts(app)[1].body.id);
  app.click("docTitleBtn");
  await app.flush();
  const input = app.document.getElementById("fsFileNameInput");
  input.value = "lost-response.md";
  input.dispatchEvent(new app.win.Event("input", { bubbles: true }));
  app.click("btnFsConfirm");
  await app.flush();
  assert.deepEqual(Object.keys(app.draftsStore), []);
});

test("a failed edit PUT keeps the recovered server copy", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-editfail-1", title: "Draft", path: "", content: "safe", updated: 1 }] });
  t.after(() => app.close());
  app.click("btnDraftRecover");
  await app.flush();
  const id = draftPuts(app)[0].body.id;
  app.routes["PUT /api/draft"] = () => jsonResponse({ success: false }, 503);
  app.type("new edits");
  await app.advance(3000);
  assert.equal(app.draftsStore[id].content, "safe");
});

test("ignoring the recovery offer deletes the stray drafts", async (t) => {
  const app = await createApp({
    drafts: [
      { id: "stray-one-111", title: "Uno", path: "", content: "uno", updated: 1 },
      { id: "stray-two-222", title: "Due", path: "/docs/b.md", content: "due", updated: 2 },
    ],
  });
  t.after(() => app.close());
  await app.flush();

  assert.equal(
    app.document.getElementById("draftRecoveryText").textContent,
    "Trovate 2 bozze non salvate dall'ultima sessione"
  );
  app.click("btnDraftIgnore");
  await app.flush();

  assert.equal(app.document.getElementById("draftRecoveryBar").classList.contains("hidden"), true);
  assert.deepEqual(draftDeletes(app).map((c) => c.query.id).sort(), ["stray-one-111", "stray-two-222"]);
  assert.deepEqual(Object.keys(app.draftsStore), []);
  assert.deepEqual(tabLabels(app), ["a.md"]);
  assert.equal(app.value(), "alpha");
});

test("no recovery bar when there are no stray drafts", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  await app.flush();
  assert.equal(app.document.getElementById("draftRecoveryBar").classList.contains("hidden"), true);
});

// --------------------------------------------------------------- history modal

test("history lists versions grouped by day and previews the newest as plain text", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  assert.equal(app.document.getElementById("actionHistory").disabled, false);
  app.click("actionHistory");
  await app.flush();
  await app.flush();

  assert.equal(historyModalOpen(app), true);
  const dialog = app.document.querySelector("#historyModal .modal-card");
  assert.equal(dialog.getAttribute("role"), "dialog");
  assert.equal(dialog.getAttribute("aria-modal"), "true");
  assert.ok(dialog.getAttribute("aria-labelledby"));

  const list = app.document.getElementById("historyList");
  assert.match(list.textContent, /Oggi/);
  assert.match(list.textContent, /Ieri/);
  assert.equal(list.querySelectorAll(".history-item").length, 2);

  const preview = app.document.getElementById("historyPreview");
  assert.equal(preview.textContent, "<b>uno</b> due");
  assert.equal(preview.querySelector("b"), null, "version content is never interpreted as HTML");
  assert.match(
    app.document.getElementById("historySummary").textContent,
    /^\+2 \/ −1 parole rispetto al testo attuale$/
  );
  assert.equal(app.saveCalls().length, 0);
});

test("restoring a version is an ordinary edit: dirty now, saved by the normal path", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  app.click("actionHistory");
  await app.flush();
  await app.flush();
  app.click("btnHistoryRestore");
  await app.flush();

  assert.equal(historyModalOpen(app), false);
  assert.equal(app.value(), "<b>uno</b> due");
  assert.equal(app.saveCalls().length, 0, "restore does not write to disk directly");
  assert.match(app.status(), /Modificato/);
  assert.equal(app.beforeUnloadBlocked(), true);

  await app.advance(600);
  assert.equal(app.saveCalls().length, 1, "the normal autosave persists the restored text");
  assert.equal(app.lastSave().body.content, "<b>uno</b> due");
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha"), "with the revision check");
});

test("restoring over unsaved edits asks first; refusing keeps buffer and modal", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  app.click("actionHistory");
  await app.flush();
  await app.flush();
  app.append(" mio lavoro");

  app.confirmAnswers.push(false);
  app.click("btnHistoryRestore");
  await app.flush();
  assert.equal(app.value(), "alpha mio lavoro");
  assert.equal(historyModalOpen(app), true);

  app.confirmAnswers.push(true);
  app.click("btnHistoryRestore");
  await app.flush();
  assert.equal(app.value(), "<b>uno</b> due");
  assert.equal(historyModalOpen(app), false);
});

test("restore is disabled for a read-only document", async (t) => {
  const app = await createApp({
    files: { "/docs/a.md": { content: "alpha", mod_time: 1000, read_only: true } },
    historyVersions: historyVersions(),
  });
  t.after(() => app.close());

  app.click("actionHistory");
  await app.flush();
  await app.flush();

  assert.equal(app.document.getElementById("historyPreview").textContent, "<b>uno</b> due");
  assert.equal(app.document.getElementById("btnHistoryRestore").disabled, true);
  app.click("btnHistoryRestore");
  await app.flush();
  assert.equal(app.value(), "alpha");
  await app.advance(600);
  assert.equal(app.saveCalls().length, 0);
});

test("a late history list for the previous document is ignored after a document change", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  const lists = deferRoute(app, "GET /api/history");
  app.click("actionHistory");
  await app.flush();
  assert.equal(lists.count, 1);

  app.emitSse("/docs/b.md");
  await app.flush();
  assert.equal(app.value(), "beta");

  lists.at(0).resolve(jsonResponse({
    path: "/docs/a.md",
    versions: historyVersions().map(({ content, ...rest }) => rest),
  }));
  await app.flush();

  assert.equal(
    app.document.getElementById("historyList").querySelectorAll(".history-item").length, 0,
    "the stale list is not rendered"
  );
  assert.equal(app.document.getElementById("historyPreview").textContent, "");
  assert.equal(app.value(), "beta");
});

test("a late history version answer is ignored after a document change", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  const versions = deferRoute(app, "GET /api/history/version");
  app.click("actionHistory");
  await app.flush();
  await app.flush();
  assert.equal(versions.count, 1, "the newest version was requested");

  app.emitSse("/docs/b.md");
  await app.flush();
  versions.at(0).resolve(jsonResponse({
    id: historyVersions()[0].id,
    time: NOW - 3600000,
    revision: revOf("fantasma tardivo"),
    content: "fantasma tardivo",
  }));
  await app.flush();

  assert.notEqual(app.document.getElementById("historyPreview").textContent, "fantasma tardivo");
  assert.equal(app.value(), "beta");
});

test("history cannot be opened for an untitled document", async (t) => {
  const app = await createApp({ activeFile: null });
  t.after(() => app.close());

  assert.equal(app.document.getElementById("actionHistory").disabled, true);
  app.press({ key: "H", code: "KeyH", ctrlKey: true, shiftKey: true });
  await app.flush();
  assert.equal(historyModalOpen(app), false);
  assert.equal(app.callsTo("GET", "/api/history").length, 0);
});

test("opening a version in a new tab leaves the current document untouched", async (t) => {
  const app = await createApp({ historyVersions: historyVersions() });
  t.after(() => app.close());

  app.click("actionHistory");
  await app.flush();
  await app.flush();
  app.click("btnHistoryOpenNew");
  await app.flush();

  assert.equal(historyModalOpen(app), false);
  assert.deepEqual(tabLabels(app), ["a.md", "Senza titolo.md"]);
  assert.equal(app.value(), "<b>uno</b> due");
  assert.equal(app.pathLabel(), "Senza titolo");
  assert.equal(app.saveCalls().length, 0);
});

// --------------------------------------------------------------- checkpoint

test("Ctrl+S sends checkpoint while autosave does not", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.append(" manuale");
  app.ctrlS();
  await app.flush();
  assert.equal(app.saveCalls().length, 1);
  assert.equal(app.lastSave().body.checkpoint, true);

  app.append(" automatico");
  await app.advance(600);
  assert.equal(app.saveCalls().length, 2);
  assert.equal(app.lastSave().body.checkpoint, false);
});

// ------------------------------------------------- ordering and stale state

test("draft requests are numbered in the order they are sent", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.append(" draft");
  app.files["/docs/a.md"] = { content: "external", mod_time: 9000 };
  await app.advance(3000);
  app.files["/docs/a.md"] = { content: "alpha", mod_time: 1000 };
  app.ctrlS();
  await app.flush();

  const put = draftPuts(app)[0].body.seq;
  const del = Number(draftDeletes(app)[0].query.seq);
  assert.ok(put > 0);
  assert.ok(del > put, "the DELETE supersedes the PUT sent before it");
});

test("a slow history version cannot replace the one selected after it", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  app.historyVersions = historyVersions();
  app.click("actionHistory");
  await app.flush();

  const pending = deferRoute(app, "GET /api/history/version");
  const [first, second] = app.document.querySelectorAll("#historyList .history-item");
  second.click();
  first.click();
  await app.flush();
  assert.equal(app.document.getElementById("btnHistoryRestore").disabled, true,
    "nothing to restore while the selection is loading");
  const [newest, older] = app.historyVersions;
  pending.at(1).resolve(jsonResponse(newest));
  await app.flush();
  pending.at(0).resolve(jsonResponse(older));
  await app.flush();

  assert.equal(app.document.getElementById("historyPreview").textContent, newest.content);
  assert.ok(first.classList.contains("selected"));
});

test("the history list is reloaded when the open document moves", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  app.historyVersions = historyVersions();
  app.append(" edit");
  app.routes["POST /api/save"] = (call) => jsonResponse({
    success: true, path: "/real/a.md", revision: revOf(call.body.content), mod_time: 2000,
  });
  app.click("actionHistory");
  await app.flush();
  await app.advance(600);

  assert.equal(app.pathLabel(), "/real/a.md");
  assert.equal(app.callsTo("GET", "/api/history").at(-1).query.path, "/real/a.md");
  assert.ok(historyModalOpen(app));
});

test("the removed-file warning is withdrawn when the file comes back", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  delete app.files["/docs/a.md"];
  await app.advance(5000);
  assert.match(app.status(), /rimosso/);

  app.files["/docs/a.md"] = { content: "alpha", mod_time: 1000 };
  await app.advance(5000);
  assert.equal(app.status(), "● Salvato");
  assert.equal(app.beforeUnloadBlocked(), false);
});

test("edits refused while the file was missing are saved when it comes back", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  delete app.files["/docs/a.md"];
  app.append(" edit");
  await app.advance(5000);
  assert.match(app.status(), /rimosso/);

  app.files["/docs/a.md"] = { content: "alpha", mod_time: 1000 };
  await app.advance(5000);
  assert.equal(app.files["/docs/a.md"].content, "alpha edit");
  assert.equal(app.status(), "● Salvato");
});

test("emptying a recovered draft persists the empty content", async (t) => {
  const app = await createApp({ drafts: [{ id: "rec-emptied-111", title: "Draft", path: "", content: "old", updated: 5 }] });
  t.after(() => app.close());
  app.click("btnDraftRecover");
  await app.flush();
  app.type("");
  await app.advance(3500);
  assert.equal(draftPuts(app).at(-1)?.body.content, "");
});

test("a recovery offer can be ignored after a page reload", async (t) => {
  const store = Object.create(null);
  store["reload-draft-1"] = { id: "reload-draft-1", title: "Draft", path: "", content: "original", updated: 42 };
  const first = await createApp({ sharedDraftsStore: store });
  assert.equal(first.document.getElementById("draftRecoveryBar").classList.contains("hidden"), false);
  await first.close();
  const second = await createApp({ sharedDraftsStore: store });
  t.after(() => second.close());
  second.click("btnDraftIgnore");
  await second.flush();
  assert.equal(store["reload-draft-1"], undefined);
});

test("recovery cannot delete an original modified after its offer", async (t) => {
  const app = await createApp({ drafts: [{ id: "changed-offer-1", title: "Draft", path: "", content: "before", updated: 1 }] });
  t.after(() => app.close());
  app.draftsStore["changed-offer-1"] = { id: "changed-offer-1", title: "Draft", path: "", content: "newer", updated: 1 };
  app.click("btnDraftRecover");
  await app.flush();
  assert.equal(app.value(), "before");
  assert.equal(app.draftsStore["changed-offer-1"].content, "newer");
  assert.ok(draftDeletes(app)[0].query.if_revision);
});
