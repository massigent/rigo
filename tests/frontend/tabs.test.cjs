// Document tabs: multiple open files, one buffer per tab.
//
// Every test drives the real controller through the real page markup. The
// tab strip is the only new surface; the invariants below pin the protocol
// consequences of a tab switch (session bump, pending-write hand-off, dirty
// flush on reactivation).

"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const {
  createApp,
  conflictBody,
  deferRoute,
  jsonResponse,
  revOf,
} = require("./harness.cjs");

function tabLabels(app) {
  return [...app.document.querySelectorAll(".doc-tab .doc-tab-label")].map((el) => el.textContent);
}

function tabCount(app) {
  return app.document.querySelectorAll(".doc-tab").length;
}

// Activation is asynchronous (it may wait for an in-flight write), so every
// click is followed by a microtask flush.
async function clickTab(app, index) {
  const tabs = app.document.querySelectorAll(".doc-tab");
  assert.ok(tabs[index], "tab index out of range");
  tabs[index].click();
  await app.flush();
}

async function openAsTab(app, path) {
  const before = app.callsTo("GET", "/api/file").length;
  app.emitSse(path);
  await app.flush();
  assert.equal(app.callsTo("GET", "/api/file").length, before + 1, "the file is read once");
}

test("two files open in two tabs and each keeps its own buffer", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  assert.deepEqual(tabLabels(app), ["a.md"]);

  await openAsTab(app, "/docs/b.md");
  assert.deepEqual(tabLabels(app), ["a.md", "b.md"]);
  assert.equal(app.pathLabel(), "/docs/b.md");
  assert.equal(app.value(), "beta");

  app.append(" uno");
  assert.equal(app.value(), "beta uno");

  clickTab(app, 0);
  await app.flush();
  assert.equal(app.pathLabel(), "/docs/a.md");
  assert.equal(app.value(), "alpha", "tab A is exactly what disk had");
  app.append(" due");

  clickTab(app, 1);
  await app.flush();
  assert.equal(app.value(), "beta uno", "tab B kept the edit made before the switch");
  assert.equal(app.beforeUnloadBlocked(), true, "the edited background tab keeps the guard armed");

  clickTab(app, 0);
  await app.flush();
  assert.equal(app.value(), "alpha due");
});

test("the dirty dot appears on the edited tab and disappears once saved", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  await openAsTab(app, "/docs/b.md");
  const dots = () => app.document.querySelectorAll(".doc-tab-dirty").length;
  assert.equal(dots(), 0);

  app.append("!");
  assert.equal(dots(), 1, "the edited tab carries the dirty dot");

  await app.advance(600); // autosave
  assert.equal(dots(), 0, "the dot is cleared by the confirmed save");
});

test("typing and saving reuse the tab nodes", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  await openAsTab(app, "/docs/b.md");
  const buttons = () => [...app.document.querySelectorAll(".doc-tab")];
  const [first, second] = buttons();

  app.append(" first");
  const dot = second.querySelector(".doc-tab-dirty");
  assert.ok(dot);
  app.append(" second");
  assert.equal(second.querySelector(".doc-tab-dirty"), dot);
  await app.advance(600);

  assert.equal(buttons()[0], first);
  assert.equal(buttons()[1], second);
  assert.equal(second.querySelector(".doc-tab-dirty"), null);
});

test("selecting the current tab cancels a still-loading open", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const files = deferRoute(app, "GET /api/file");
  app.emitSse("/docs/b.md");
  await app.flush();
  await clickTab(app, 0);

  files.at(0).resolve(jsonResponse({ path: "/docs/b.md", content: "beta", revision: revOf("beta") }));
  await app.flush();

  assert.deepEqual(tabLabels(app), ["a.md"]);
  assert.equal(app.value(), "alpha");
});

test("closing two tabs around a pending write keeps the right neighbour", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  await openAsTab(app, "/docs/b.md");
  await openAsTab(app, "/docs/c.md");
  const saves = deferRoute(app, "POST /api/save");
  app.append("!");
  await app.advance(600);
  const closeButtons = app.document.querySelectorAll(".doc-tab-close");
  closeButtons[2].click(); // Waits for C's write.
  closeButtons[0].click(); // Closes A and moves C's index.
  saves.at(0).resolve(jsonResponse({ success: true, path: "/docs/c.md", revision: revOf("gamma!") }));
  await app.flush();

  assert.deepEqual(tabLabels(app), ["b.md"]);
  assert.equal(app.value(), "beta");
  assert.equal(app.confirmMessages.length, 0, "C was saved before closing");
});

test("a file already open in another tab is raised, not re-read", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  await openAsTab(app, "/docs/b.md");
  app.append(" edit");
  await app.advance(600); // flush on... still on B, plain autosave

  // Raise A through the recents list: no re-read, no new tab.
  const readsBefore = app.callsTo("GET", "/api/file").length;
  app.emitSse("/docs/a.md");
  await app.flush();
  assert.equal(app.callsTo("GET", "/api/file").length, readsBefore, "an open file is never re-read");
  assert.deepEqual(tabLabels(app), ["a.md", "b.md"], "raising a tab does not duplicate it");
  assert.equal(app.pathLabel(), "/docs/a.md");

  // Raising B back also re-uses the tab, with its own buffer.
  app.emitSse("/docs/b.md");
  await app.flush();
  assert.equal(app.value(), "beta edit");
});

test("closing a dirty tab asks for consent; refusing keeps it, accepting discards", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  await openAsTab(app, "/docs/b.md");
  app.append(" typed");

  // The close button of the active tab B. Refuse first: the harness default
  // answer is "yes", so the refusal must be queued explicitly.
  app.confirmAnswers.push(false);
  app.document.querySelectorAll(".doc-tab .doc-tab-close")[1].click();
  await app.flush();
  assert.equal(app.confirmMessages.length, 1);
  assert.equal(tabCount(app), 2, "refused: the tab stays");

  app.confirmAnswers.push(true);
  app.document.querySelectorAll(".doc-tab .doc-tab-close")[1].click();
  await app.flush();
  assert.equal(app.confirmMessages.length, 2);
  assert.deepEqual(tabLabels(app), ["a.md"], "accepted: the tab is gone");
  assert.equal(app.pathLabel(), "/docs/a.md");
  assert.equal(app.value(), "alpha");

  // The discarded buffer is gone for good: the guard is not armed by it.
  assert.equal(app.beforeUnloadBlocked(), false);
});

test("closing a clean tab needs no consent and adopts the left neighbour", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  await openAsTab(app, "/docs/b.md");
  await openAsTab(app, "/docs/c.md");
  assert.deepEqual(tabLabels(app), ["a.md", "b.md", "c.md"]);

  // Close the middle tab (not the active one): no confirmation, no adoption.
  app.document.querySelectorAll(".doc-tab .doc-tab-close")[1].click();
  await app.flush();
  assert.equal(app.confirmMessages.length, 0);
  assert.deepEqual(tabLabels(app), ["a.md", "c.md"]);
  assert.equal(app.pathLabel(), "/docs/c.md", "closing a background tab does not move the screen");

  // Close the active tab: the left neighbour takes over.
  app.document.querySelectorAll(".doc-tab .doc-tab-close")[1].click();
  await app.flush();
  assert.deepEqual(tabLabels(app), ["a.md"]);
  assert.equal(app.pathLabel(), "/docs/a.md");
});

test("closing the last tab leaves a fresh untitled document", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.document.querySelectorAll(".doc-tab .doc-tab-close")[0].click();
  await app.flush();
  assert.equal(app.confirmMessages.length, 0, "a clean buffer needs no consent");
  assert.deepEqual(tabLabels(app), ["Senza titolo.md"]);
  assert.equal(app.pathLabel(), "Senza titolo");
  assert.equal(app.value(), "");
  assert.equal(app.beforeUnloadBlocked(), false);

  // The fresh document is a real, saveable one.
  app.append("nuovo");
  await app.advance(600);
  assert.equal(app.saveCalls().length, 0, "still untitled: no autosave, no dialog");
});

test("a rename relabels the tab instead of opening a second one", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  await openAsTab(app, "/docs/b.md");
  await clickTab(app, 0); // back on a.md

  app.click("docTitleBtn"); // rename dialog for the active document
  await app.flush();
  assert.equal(app.fsModalOpen(), true);
  const input = app.document.getElementById("fsFileNameInput");
  assert.equal(input.value, "a.md");
  input.value = "z.md";
  app.click("btnFsConfirm");
  await app.flush();

  assert.equal(app.callsTo("POST", "/api/rename").length, 1);
  assert.equal(app.renameCalls()[0].body.new_path, "/docs/z.md");
  assert.deepEqual(tabLabels(app), ["z.md", "b.md"], "the tab follows the new path");
  assert.equal(app.pathLabel(), "/docs/z.md");
});

test("switching tabs waits for the in-flight save so its baseline lands in the left tab", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  const saves = deferRoute(app, "POST /api/save");
  await openAsTab(app, "/docs/b.md");
  await clickTab(app, 0); // back on a.md
  assert.equal(app.pathLabel(), "/docs/a.md");

  app.append(" while-switching");
  await app.advance(600);
  assert.equal(saves.count, 1, "the autosave is on the wire");

  // Switch away while the save is pending: the switch must not adopt B until
  // the save of A has confirmed (otherwise A would keep a stale baseline and
  // every later save would conflict).
  clickTab(app, 1);
  await app.flush();
  assert.equal(app.pathLabel(), "/docs/a.md", "no adoption while the write is in flight");

  saves.at(0).resolve(jsonResponse({
    success: true,
    path: "/docs/a.md",
    revision: revOf("alpha while-switching"),
    read_only: false,
  }));
  await app.flush(); // No timer tick needed once the write settles.
  assert.equal(app.pathLabel(), "/docs/b.md");

  // Back on A: clean, with the *confirmed* revision as the next baseline.
  clickTab(app, 0);
  await app.flush();
  assert.equal(app.status(), "\u25cf Salvato");
  app.append(" piu");
  await app.advance(600);
  assert.equal(app.lastSave().body.path, "/docs/a.md");
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha while-switching"),
    "the in-flight save confirmed in the tab it belonged to");
});

test("opening another file during a save preserves the receipt for the original tab", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const saves = deferRoute(app, "POST /api/save");
  app.append("!");
  await app.advance(600);
  await openAsTab(app, "/docs/b.md"); // must not wait on A
  assert.equal(app.value(), "beta");
  assert.equal(app.beforeUnloadBlocked(), true);

  saves.at(0).resolve(jsonResponse({ success: true, path: "/docs/a.md", revision: revOf("alpha!") }));
  await app.flush();
  assert.equal(app.status(), "● Salvato", "A's answer does not touch B's status");
  assert.equal(app.beforeUnloadBlocked(), false, "the saved background version is no longer at risk");
  await clickTab(app, 0);
  assert.equal(app.value(), "alpha!");
  assert.equal(app.status(), "● Salvato");
  assert.equal(saves.count, 1, "returning should not re-save the already confirmed text");
  app.append("?");
  await app.advance(600);
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha!"));
});

test("New stays immediate; a switch back waits for the save and flushes only newer edits", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const saves = deferRoute(app, "POST /api/save");
  app.append("!");
  await app.advance(600);
  app.append("?");
  app.click("actionNew");
  assert.equal(app.value(), "");
  await clickTab(app, 0);
  assert.equal(app.pathLabel(), "Senza titolo", "the target tab's write is still in flight");
  assert.equal(saves.count, 1);

  saves.at(0).resolve(jsonResponse({ success: true, path: "/docs/a.md", revision: revOf("alpha!") }));
  await app.flush();
  assert.equal(app.value(), "alpha!?");
  assert.equal(saves.count, 2, "newer edits are sent once, with the confirmed baseline");
  assert.equal(app.lastSave().body.content, "alpha!?");
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha!"));
  assert.equal(app.beforeUnloadBlocked(), true, "newer edits are not marked saved early");
  saves.at(1).resolve(jsonResponse({ success: true, path: "/docs/a.md", revision: revOf("alpha!?") }));
  await app.flush();
  assert.equal(app.beforeUnloadBlocked(), false);
});

test("a newer tab action can cancel an activation waiting for a detached save", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const saves = deferRoute(app, "POST /api/save");
  app.append("!");
  await app.advance(600);
  await openAsTab(app, "/docs/b.md");
  await clickTab(app, 0); // waiting for A
  await openAsTab(app, "/docs/c.md");
  saves.at(0).resolve(jsonResponse({ success: true, path: "/docs/a.md", revision: revOf("alpha!") }));
  await app.flush();
  assert.equal(app.value(), "gamma", "the older activation does not steal the screen");
  await clickTab(app, 0);
  assert.equal(app.value(), "alpha!");
  assert.equal(app.status(), "● Salvato");
  assert.equal(saves.count, 1);
});

test("a detached save conflict leaves the original draft dirty without a prompt or retry", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const saves = deferRoute(app, "POST /api/save");
  app.append(" draft");
  app.ctrlS();
  await app.flush();
  await openAsTab(app, "/docs/b.md");
  saves.at(0).resolve(jsonResponse(conflictBody("revision_mismatch", revOf("external")), 409));
  await app.flush();
  assert.equal(app.confirmMessages.length, 0, "the original explicit save no longer owns the screen");
  await clickTab(app, 0);
  await app.advance(700);
  assert.equal(app.value(), "alpha draft");
  assert.match(app.status(), /non confermato/);
  assert.equal(app.beforeUnloadBlocked(), true);
  assert.equal(saves.count, 1);
  app.ctrlS();
  await app.flush();
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha"));
  assert.equal(app.lastSave().body.force, false);
});

test("a confirmed detached save does not authorize overwriting a genuine external edit", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const handleSave = app.routes["POST /api/save"];
  const saves = deferRoute(app, "POST /api/save");
  app.append("!");
  await app.advance(600);
  app.append(" draft");
  await openAsTab(app, "/docs/b.md");
  saves.at(0).resolve(jsonResponse({ success: true, revision: revOf("alpha!") }));
  await app.flush();
  app.files["/docs/a.md"].content = "external";
  app.routes["POST /api/save"] = handleSave;

  await clickTab(app, 0);
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha!"));
  assert.equal(app.lastSave().body.force, false);
  assert.equal(app.files["/docs/a.md"].content, "external");
  assert.equal(app.value(), "alpha! draft");
  assert.match(app.status(), /Modificato su disco/);
  assert.equal(app.beforeUnloadBlocked(), true);
  assert.equal(app.confirmMessages.length, 0);
});

test("closing onto a tab with a detached save consumes the receipt before adopting it", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const saves = deferRoute(app, "POST /api/save");
  app.append(" saved");
  await app.advance(600);
  await openAsTab(app, "/docs/b.md");
  app.document.querySelector(".doc-tab.active .doc-tab-close").click();
  await app.flush();
  assert.equal(app.value(), "beta");
  saves.at(0).resolve(jsonResponse({ success: true, revision: revOf("alpha saved") }));
  await app.flush();
  assert.deepEqual(tabLabels(app), ["a.md"]);
  assert.equal(app.status(), "● Salvato");
  assert.equal(saves.count, 1);
});

test("returning to a tab after a detached rename uses the destination, never the old source", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const renames = deferRoute(app, "POST /api/rename");
  app.append("!");
  app.click("docTitleBtn");
  await app.flush();
  app.document.getElementById("fsFileNameInput").value = "renamed.md";
  app.click("btnFsConfirm");
  await app.flush();
  assert.equal(renames.count, 1);
  app.append(" more");
  const saves = deferRoute(app, "POST /api/save");
  await openAsTab(app, "/docs/b.md");
  renames.at(0).resolve(jsonResponse({ success: true, path: "/docs/renamed.md", revision: revOf("alpha!") }));
  await app.flush();
  assert.equal(app.pathLabel(), "/docs/b.md");

  const readsBefore = app.callsTo("GET", "/api/file").length;
  app.emitSse("/docs/renamed.md"); // raise the renamed tab instead of reading a duplicate
  await app.flush();
  assert.deepEqual(tabLabels(app), ["renamed.md", "b.md"]);
  assert.equal(app.callsTo("GET", "/api/file").length, readsBefore);
  assert.equal(app.value(), "alpha! more");
  assert.equal(saves.count, 1);
  assert.equal(app.lastSave().body.path, "/docs/renamed.md");
  assert.equal(app.lastSave().body.expected_revision, revOf("alpha!"));
  assert.equal(app.files["/docs/a.md"], undefined);
});

test("a new document gets its own untitled tab", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.append("bozza");
  app.click("actionNew");
  await app.flush();
  assert.deepEqual(tabLabels(app), ["a.md", "Senza titolo.md"]);
  assert.equal(app.value(), "");
  assert.equal(app.pathLabel(), "Senza titolo");

  // The dirty draft is intact in its own tab.
  clickTab(app, 0);
  await app.flush();
  assert.equal(app.value(), "alphabozza");
  assert.equal(app.saveCalls().length, 1, "reactivation flushed the draft");
  assert.equal(app.lastSave().body.content, "alphabozza");
});

test("read-only tabs keep their lock across switches", async (t) => {
  const app = await createApp({
    files: {
      "/docs/a.md": { content: "alpha", mod_time: 1000 },
      "/docs/ro.md": { content: "locked", mod_time: 2000, read_only: true },
    },
  });
  t.after(() => app.close());

  await openAsTab(app, "/docs/ro.md");
  assert.equal(app.statusKind(), "save-status readonly");
  assert.equal(app.editor.readOnly, true);

  clickTab(app, 0);
  await app.flush();
  assert.equal(app.editor.readOnly, false, "the lock does not leak into the other tab");

  clickTab(app, 1);
  await app.flush();
  assert.equal(app.editor.readOnly, true, "the lock is restored with the tab");
  assert.equal(app.statusKind(), "save-status readonly");
});
