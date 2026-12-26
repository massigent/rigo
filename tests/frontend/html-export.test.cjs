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
  const app = await createApp({ files: { "/docs/a.md": { content: markdown, mod_time: 1000 } } });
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
    "img/locale.png", "images/foto%20mia.png", "private.png", "win%20foto.png",
    "images/file%23%3F%25%20name.png", "windows.png",
    "images/hash%23query%3Fpercent%25%20space.png", "images/bad%25zz.png",
    "data:image/png;base64,AAAA", "blob:https://example.test/id", "https://example.test/img.png",
  ]);
  assert.equal(doc.querySelector('a[href="https://esempio.it/?token=abc"]')?.textContent, "legitimate token query");
  assert.equal(app.document.querySelector("#previewContent img").getAttribute("src"), liveSrc);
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
