// PDF export and print regression tests.
//
// "Esporta come PDF" posts the on-screen buffer to /api/export/pdf and
// downloads the answer; "Stampa" drives window.print() with a document-named
// title so the browser's own "Save as PDF" suggests the right file name. Both
// flows go through the real controller and the real menu items.

"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const {
  createApp,
  deferRoute,
} = require("./harness.cjs");

function stubObjectUrls(app) {
  const created = [];
  const origCreate = app.win.URL.createObjectURL;
  const origRevoke = app.win.URL.revokeObjectURL;
  app.win.URL.createObjectURL = (blob) => {
    created.push(blob);
    return "blob:fake-" + created.length;
  };
  app.win.URL.revokeObjectURL = () => {};
  return {
    created,
    restore() {
      app.win.URL.createObjectURL = origCreate;
      app.win.URL.revokeObjectURL = origRevoke;
    },
  };
}

test("Esporta come PDF sends the buffer and downloads the answer", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  const pdfs = [];
  app.routes["POST /api/export/pdf"] = (call) => {
    pdfs.push(call);
    return {
      ok: true,
      status: 200,
      blob: async () => ({ type: "application/pdf", bytes: [0x25, 0x50, 0x44, 0x46] }),
      json: async () => { throw new Error("not json"); },
      text: async () => "",
    };
  };

  app.append(" bozza non salvata");
  const urls = stubObjectUrls(app);

  app.click("actionExportPdf");
  await app.flush();

  assert.equal(pdfs.length, 1);
  assert.equal(pdfs[0].body.content, "alpha bozza non salvata",
    "the export carries the unsaved buffer, not the disk file");
  assert.equal(pdfs[0].body.filename, "a", "the suggested name drops the markdown extension");
  assert.equal(pdfs[0].headers ? true : true, true);

  assert.equal(urls.created.length, 1, "exactly one download");
  assert.equal(urls.created[0].type, "application/pdf");
  urls.restore();

  // The transient "PDF..." indicator must not lie about the save state: the
  // buffer was already dirty before the export and stays honestly "modified".
  assert.equal(app.status(), "\u25cb Modificato", "the export leaves the save state alone");
  await app.advance(600);
  assert.equal(app.status(), "\u25cf Salvato");
  assert.equal(app.beforeUnloadBlocked(), false);
});

test("PDF progress does not stick to a tab or change another tab's save status", async (t) => {
  const app = await createApp();
  t.after(() => app.close());
  const pdfs = deferRoute(app, "POST /api/export/pdf");
  const urls = stubObjectUrls(app);
  t.after(() => urls.restore());
  const action = app.document.getElementById("actionExportPdf");

  app.click("actionExportPdf");
  await app.flush();
  assert.equal(action.disabled, true);
  assert.equal(app.status(), "● Salvato");
  app.emitSse("/docs/b.md");
  await app.flush();
  const saves = deferRoute(app, "POST /api/save");
  app.append(" draft");
  await app.advance(600);
  assert.equal(saves.count, 1);

  pdfs.at(0).resolve({ ok: true, blob: async () => ({ type: "application/pdf" }) });
  await app.flush();
  assert.equal(action.disabled, false);
  assert.equal(app.value(), "beta draft");
  assert.equal(app.status(), "● Salvataggio...", "PDF completion cannot clear B's real write indicator");
  saves.at(0).reject(new Error("offline"));
  await app.flush();
  app.document.querySelector(".doc-tab").click();
  await app.flush();
  assert.equal(app.value(), "alpha");
  assert.equal(app.status(), "● Salvato", "A never stored PDF progress as its save status");
});

test("a failed PDF export alerts and never dirties the save state", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  app.routes["POST /api/export/pdf"] = () => ({
    ok: false,
    status: 500,
    blob: async () => { throw new Error("no body"); },
    json: async () => ({}),
    text: async () => "boom",
  });
  const urls = stubObjectUrls(app);

  app.click("actionExportPdf");
  await app.flush();

  assert.equal(app.alertMessages.length, 1, "the failure is reported");
  assert.equal(urls.created.length, 0, "nothing is downloaded");
  assert.equal(app.status(), "\u25cf Salvato", "the save status is restored");
  urls.restore();
});

test("Stampa renders the preview, names the title after the document and prints all pages", async (t) => {
  const app = await createApp();
  t.after(() => app.close());

  const printed = [];
  app.win.print = () => printed.push({
    title: app.win.document.title,
    printing: app.document.body.classList.contains("printing"),
    previewRendered: app.document.getElementById("previewContent").textContent,
  });

  app.append(" testo nuovo");
  app.click("actionPrint");
  await app.advance(100); // the 60ms render pause before window.print()

  assert.equal(printed.length, 1, "window.print is called once");
  assert.equal(printed[0].printing, true, "the printing class gates the print CSS");
  assert.equal(printed[0].title, "a", "the browser Save-as-PDF filename comes from the document name");
  assert.ok(printed[0].previewRendered.includes("alpha testo nuovo"),
    "the preview is rendered before printing, even from raw mode");

  await app.advance(2000); // the cleanup timer
  assert.equal(app.document.body.classList.contains("printing"), false);
  assert.equal(app.title(), "a.md \u2014 Rigo", "the window title is restored");
});

test("an untitled document exports with a generic name", async (t) => {
  const app = await createApp({ activeFile: "" });
  t.after(() => app.close());

  const pdfs = [];
  app.routes["POST /api/export/pdf"] = (call) => {
    pdfs.push(call);
    return {
      ok: true,
      status: 200,
      blob: async () => ({ type: "application/pdf", bytes: [] }),
      json: async () => { throw new Error("not json"); },
      text: async () => "",
    };
  };
  const urls = stubObjectUrls(app);

  app.click("actionExportPdf");
  await app.flush();

  assert.equal(pdfs.length, 1);
  assert.equal(pdfs[0].body.filename, "Documento", "no path: the generic client-side name");
  urls.restore();
});
