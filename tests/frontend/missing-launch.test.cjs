"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { createApp } = require("./harness.cjs");

test("a deliberately launched missing Markdown path stays bound across reload and creates only after editing", async (t) => {
  const path = "/docs/rigo nuovo.md";
  const first = await createApp({ activeFile: path, createMissing: true });
  assert.equal(first.pathLabel(), path);
  assert.equal(first.value(), "");
  assert.equal(first.status(), "○ Non salvato", "a path not on disk must not be labelled saved");
  assert.equal(first.callsTo("POST", "/api/save").length, 0, "boot must not create a file");
  assert.equal(first.beforeUnloadBlocked(), false);
  await first.advance(5100);
  assert.equal(first.status(), "○ Non salvato");
  // Close the first page and boot the real scripts in a fresh jsdom page,
  // with the same missing active path, as on a browser reload.
  await first.close();
  const app = await createApp({ activeFile: path, createMissing: true });
  t.after(() => app.close());
  await app.advance(5100);
  assert.equal(app.status(), "○ Non salvato", "the watchdog must preserve the state after reload");
  assert.equal(app.pathLabel(), path);
  assert.equal(app.callsTo("POST", "/api/save").length, 0);

  app.append("# Nuovo");
  await app.advance(600);
  assert.equal(app.saveCalls().length, 1);
  assert.equal(app.lastSave().body.path, path);
  assert.equal(app.lastSave().body.expected_revision, "");
});

test("a forwarded missing path opens as a new bound document", async (t) => {
  const path = "/docs/forwarded.md";
  const app = await createApp();
  t.after(() => app.close());
  app.emitSse({ path, create_missing: true });
  await app.flush();
  assert.equal(app.pathLabel(), path);
  assert.equal(app.value(), "");
  assert.equal(app.status(), "○ Non salvato", "a forwarded missing path is not saved yet");
  assert.equal(app.callsTo("POST", "/api/save").length, 0);

  app.type("new text");
  app.ctrlS();
  await app.flush();
  assert.equal(app.lastSave().body.path, path);
  assert.equal(app.lastSave().body.expected_revision, "");
});

test("an invalid launch path is reported without binding it as the active document", async (t) => {
  const app = await createApp({ activeFile: "", launchError: "Estensione non supportata: apri un file Markdown." });
  t.after(() => app.close());
  assert.match(app.status(), /Estensione non supportata/);
  assert.equal(app.pathLabel(), "Senza titolo");
  assert.equal(app.value().length > 0, true, "the normal welcome document remains available");
  assert.equal(app.callsTo("POST", "/api/save").length, 0);
});

test("an invalid forwarded path is visible and does not change the open document", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const pathBefore = app.pathLabel();
  const textBefore = app.value();
  app.emitSse({ error: "Estensione non supportata: apri un file Markdown." });
  await app.flush();
  assert.match(app.status(), /Estensione non supportata/);
  assert.equal(app.pathLabel(), pathBefore);
  assert.equal(app.value(), textBefore);
  assert.equal(app.alertMessages.length, 0);
});

test("a file appearing after opening a missing path is a conflict, never a forced overwrite", async (t) => {
  const path = "/docs/race.md";
  const app = await createApp({ activeFile: path, createMissing: true });
  t.after(() => app.close());
  app.append("my text");
  app.files[path] = { content: "other writer", mod_time: 5000 };
  app.ctrlS();
  await app.flush();
  assert.equal(app.saveCalls().length, 1);
  assert.equal(app.lastSave().body.expected_revision, "");
  assert.notEqual(app.lastSave().body.force, true);
  assert.equal(app.confirmMessages.length, 0);
});

test("a previously existing then deleted document is not reopened as a creatable path", async (t) => {
  const path = "/docs/a.md";
  const app = await createApp({ activeFile: path, files: { [path]: null } });
  t.after(() => app.close());
  assert.equal(app.status(), "⚠️ Il documento attivo non esiste piu'");
  assert.equal(app.pathLabel(), "Senza titolo");
  assert.equal(app.callsTo("POST", "/api/save").length, 0);
});

test("missing launch remains unsaved after reload and watchdog, while an external creation is not adopted", async (t) => {
  const path = "/docs/reload-new.md";
  const first = await createApp({ activeFile: path, createMissing: true });
  await first.advance(5100);
  assert.equal(first.status(), "○ Non salvato");
  await first.close();
  const second = await createApp({ activeFile: path, createMissing: true });
  t.after(() => second.close());
  await second.advance(5100);
  assert.equal(second.status(), "○ Non salvato");
  second.files[path] = { content: "external", mod_time: 99 };
  await second.advance(5100);
  assert.equal(second.value(), "");
  assert.match(second.status(), /Cambiato su disco/);
});
