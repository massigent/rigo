"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { createApp } = require("./harness.cjs");

async function render(app) {
  app.click("btnModeSplit");
  await app.advance(300);
}

function imageURL(app) {
  return app.document.querySelector("#previewContent img")?.getAttribute("src") || "";
}

test("untitled recovered documents omit the document parameter for local images", async (t) => {
  const app = await createApp({ drafts: [
    { id: "recovered-img-123", title: "Immagini", content: "![Locale](img/locale.png)" },
  ] });
  t.after(() => app.close());

  await app.flush();
  app.click("btnDraftRecover");
  await app.flush();
  await render(app);

  assert.match(imageURL(app), /\/api\/asset\?path=/);
  assert.doesNotMatch(imageURL(app), /(?:^|[?&])document=/);
});

test("local image requests stay bound to their document when switching tabs", async (t) => {
  const app = await createApp({ files: {
    "/docs/a.md": { content: "![A](img/a.png)", mod_time: 1000 },
    "/docs/b.md": { content: "![B](img/b.png)", mod_time: 1000 },
  } });
  t.after(() => app.close());

  await render(app);
  assert.match(imageURL(app), /document=%2Fdocs%2Fa\.md/);

  app.emitSse("/docs/b.md");
  await app.flush();
  await render(app);
  assert.match(imageURL(app), /document=%2Fdocs%2Fb\.md/);

  app.document.querySelectorAll(".doc-tab")[0].click();
  await app.flush();
  await render(app);
  assert.match(imageURL(app), /document=%2Fdocs%2Fa\.md/);
});
