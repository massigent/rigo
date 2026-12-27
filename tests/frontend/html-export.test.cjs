"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { createApp } = require("./harness.cjs");

async function exportHtml(app) {
  let html = "";
  const OriginalBlob = app.win.Blob;
  app.win.Blob = class CapturedBlob extends OriginalBlob {
    constructor(parts, options) {
      super(parts, options);
      html = parts.map((part) => String(part)).join("");
    }
  };
  app.win.URL.createObjectURL = () => "blob:test-export";
  app.win.URL.revokeObjectURL = () => {};
  app.win.HTMLAnchorElement.prototype.click = function () {};
  app.click("actionExportHtml");
  await app.flush();
  app.win.Blob = OriginalBlob;
  return html;
}

async function render(app) {
  app.click("btnModeSplit");
  await app.advance(300);
}

test("standalone HTML exports safe image URLs and preserves authored token-query links", async (t) => {
  const markdown = [
    "![relative](img/locale.png)",
    "![posix](/docs/images/foto%20mia.png)",
    "![outside](/secret/private.png)",
    "![windows](C%3A%5Cdocs%5Cimages%5Cwin%20foto.png)",
    "![file-posix](file:///docs/images/file%23%3F%25%20name.png)",
    "![file-windows](file:///C:/elsewhere/windows.png)",
    "![special](/docs/images/hash%23query%3Fpercent%25%20space.png)",
    "![bad-percent](/docs/images/bad%zz.png)",
    "[legitimate token query](https://esempio.it/?token=abc)",
    "![data](data:image/png;base64,AAAA)",
    "![blob](blob:https://example.test/id)",
    "![remote](https://example.test/img.png)",
  ].join("\n\n");
  const app = await createApp({
    files: { "/docs/a.md": { content: markdown, mod_time: 1000 } },
    assets: {
      "/docs/img/locale.png": { bytes: [1, 2, 3], type: "image/png" },
      "/docs/images/foto mia.png": { bytes: [4, 5], type: "image/jpeg" },
    },
  });
  t.after(() => app.close());
  await render(app);

  const liveSrc = app.document.querySelector("#previewContent img").getAttribute("src");
  assert.match(liveSrc, /\/api\/asset\?/);
  assert.match(liveSrc, /token=test-token/);

  const html = await exportHtml(app);
  assert.doesNotMatch(html, /test-token|\/api\/asset|document=%2Fdocs%2Fa\.md/);
  const doc = new app.win.DOMParser().parseFromString(html, "text/html");
  const urls = Array.from(doc.querySelectorAll("img")).map((img) => img.getAttribute("src"));
  assert.deepEqual(urls, [
    "data:image/png;base64,AQID", "data:image/jpeg;base64,BAU=", "private.png", "win%20foto.png",
    "file%23%3F%25%20name.png", "windows.png", "hash%23query%3Fpercent%25%20space.png", "bad%25zz.png",
    "data:image/png;base64,AAAA", "blob:https://example.test/id", "https://example.test/img.png",
  ]);
  assert.equal(app.callsTo("GET", "/api/asset").length, 8);
  assert.equal(app.alertMessages.length, 1);
  assert.match(app.alertMessages[0], /6 immagini non sono state incorporate/);
  assert.equal(doc.querySelector('a[href="https://esempio.it/?token=abc"]')?.textContent, "legitimate token query");
  assert.equal(app.document.querySelector("#previewContent img").getAttribute("src"), liveSrc);
});

test("HTML export uses the click-time document snapshot while assets are pending", async (t) => {
  const markdown = "# Original\n\n![asset](img/pending.png)";
  const app = await createApp({ files: { "/docs/a.md": { content: markdown, mod_time: 1000 } } });
  t.after(() => app.close());
  await render(app);
  let resolveAsset;
  app.routes["GET /api/asset"] = () => new Promise((resolve) => {
    resolveAsset = () => resolve({
      ok: true,
      status: 200,
      arrayBuffer: async () => Uint8Array.from([9]).buffer,
      headers: { get: () => "image/png" },
    });
  });
  let html = "";
  const OriginalBlob = app.win.Blob;
  app.win.Blob = class extends OriginalBlob {
    constructor(parts, options) { super(parts, options); html = parts.map(String).join(""); }
  };
  app.win.URL.createObjectURL = () => "blob:snapshot";
  app.win.URL.revokeObjectURL = () => {};
  app.win.HTMLAnchorElement.prototype.click = function () {};
  app.click("actionExportHtml");
  await app.flush();
  app.type("# Changed after click");
  resolveAsset();
  await app.flush();
  app.win.Blob = OriginalBlob;
  assert.match(html, /<h1[^>]*>Original<\/h1>/);
  assert.doesNotMatch(html, /Changed after click/);
  assert.match(html, /data:image\/png;base64,CQ==/);
});

test("HTML export warns in the singular when one local image cannot be embedded", async (t) => {
  const app = await createApp({
    files: { "/docs/a.md": { content: "![missing](img/missing.png)", mod_time: 1000 } },
  });
  t.after(() => app.close());
  await render(app);
  const html = await exportHtml(app);
  const doc = new app.win.DOMParser().parseFromString(html, "text/html");
  assert.equal(doc.querySelector("img")?.getAttribute("src"), "img/missing.png");
  assert.equal(app.alertMessages.length, 1);
  assert.equal(
    app.alertMessages[0],
    "Avviso: 1 immagine non è stata incorporata nell'esportazione HTML.",
  );
});

test("live task checkboxes still edit their source after standalone export", async (t) => {
  const app = await createApp({ files: { "/docs/a.md": {
    content: "- [ ] export-safe task", mod_time: 1000,
  } } });
  t.after(() => app.close());
  await render(app);
  await exportHtml(app);
  const checkbox = app.document.querySelector("#previewContent input[type=checkbox]");
  assert.ok(checkbox);
  assert.equal(checkbox.disabled, false);
  checkbox.click();
  await app.flush();
  assert.match(app.value(), /- \[x\] export-safe task/);
});

test("standalone HTML strips absolute local links but preserves authored safe links and live preview", async (t) => {
  const markdown = [
    "[posix](/private/doc.pdf)",
    "[encoded](%2Fprivate%2Fencoded.pdf)",
    "[malformed](%2Fprivate%2Fbad%zz.pdf)",
    "[double](%252Fprivate%252Fsecret.pdf)",
    "[drive](C%3A%2Fprivate%2Fdoc.pdf)",
    "[drive-back](C%3A%5Cprivate%5Cdoc.pdf)",
    "[unc](%5C%5Cserver%5Cshare%5Cdoc.pdf)",
    "[file](file:///private/doc.pdf)",
    "[home](~/private/doc.pdf)",
    "[relative](../notes/report.pdf)",
    "[web](https://example.org/a)",
    "[mail](mailto:test@example.org)",
    "[anchor](#section)",
  ].join("\n\n");
  const app = await createApp({ files: { "/docs/a.md": { content: markdown, mod_time: 1 } } });
  t.after(() => app.close());
  await render(app);
  const liveBefore = app.document.querySelector("#previewContent").innerHTML;
  const html = await exportHtml(app);
  const doc = new app.win.DOMParser().parseFromString(html, "text/html");
  const links = Object.fromEntries([...doc.querySelectorAll("a")].map((a) => [a.textContent, a.getAttribute("href")]));
  for (const label of ["posix", "encoded", "malformed", "double", "drive", "drive-back", "unc", "file", "home"]) assert.equal(links[label], null, label);
  assert.equal(links.relative, "../notes/report.pdf");
  assert.equal(links.web, "https://example.org/a");
  assert.equal(links.mail, "mailto:test@example.org");
  assert.equal(links.anchor, "#section");
  assert.equal(app.document.querySelector("#previewContent").innerHTML, liveBefore);
});
