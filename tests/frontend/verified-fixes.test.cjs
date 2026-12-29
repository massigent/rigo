// Regression tests for the verified-defects fix batch:
// sanitize.js hardening (deep nesting, URL backslash //, reserved ids),
// remote https images in the preview, file_too_large UI, PDF loss-counter
// warning, Italian copy-code button, keyboard outline, and the
// prefers-reduced-motion default for typewriter scrolling.

"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const { createApp, jsonResponse } = require("./harness.cjs");

async function withDoc(text, check) {
  const app = await createApp({ files: { "/docs/a.md": { content: text, mod_time: 1000 } } });
  try {
    app.click("btnModeSplit");
    await app.advance(500);
    await check(app);
  } finally {
    await app.close();
  }
}

// --- sanitize.js: depth ----------------------------------------------------

test("sanitize survives 10000 nested divs (iterative, capped, text kept)", async () => {
  const app = await createApp();
  try {
    const clean = app.win.RigoSanitizer.clean;
    const deep = "<div>".repeat(10000) + "deep text" + "</div>".repeat(10000);
    let out;
    assert.doesNotThrow(() => { out = clean(deep); });
    assert.ok(out.includes("deep text"), "innermost text survives the cap");
    const divCount = (out.match(/<div/g) || []).length;
    assert.ok(divCount <= 202, `output nesting is capped, got ${divCount} divs`);
    // Dropped-with-content subtrees still vanish at any depth.
    const withScript = "<div>".repeat(5000) + "<script>alert(1)</script>alive" + "</div>".repeat(5000);
    const out2 = clean(withScript);
    assert.ok(!out2.includes("<script") && !out2.includes("alert(1)"), "script dropped deep inside");
    assert.ok(out2.includes("alive"));
  } finally {
    await app.close();
  }
});

test("sanitize fails closed (escaped text) when parsing throws", async () => {
  const app = await createApp();
  try {
    const original = app.win.DOMParser;
    app.win.DOMParser = class {
      parseFromString() { throw new Error("boom"); }
    };
    try {
      const out = app.win.RigoSanitizer.clean('<p onclick="x">hi</p>');
      assert.ok(!out.includes("<p"), "no markup survives a sanitizer failure");
      assert.ok(out.includes("&lt;p"), "source is shown as escaped text");
    } finally {
      app.win.DOMParser = original;
    }
  } finally {
    await app.close();
  }
});

// --- sanitize.js: URLs -----------------------------------------------------

test("sanitize rejects scheme-relative and backslash URLs, keeps normal ones", async () => {
  const app = await createApp();
  try {
    const clean = app.win.RigoSanitizer.clean;
    const cases = [
      ['<a href="//evil.example/x">x</a>', 'href='],
      ['<a href="\\\\evil.example\\x">x</a>', 'href='],
      ['<a href="https:\\\\evil.example">x</a>', 'href='],
      ['<img src="//evil.example/t.png">', 'src='],
      ['<img src="a\\b.png">', 'src='],
    ];
    for (const [html, forbidden] of cases) {
      const out = clean(html);
      assert.ok(!out.includes(forbidden), `${html} -> ${out} must drop ${forbidden}`);
    }
    // Untouched: ordinary https, relative paths, and a backslash after the
    // first slash of the path (not before it).
    assert.ok(clean('<a href="https://example.com/x">x</a>').includes('href="https://example.com/x"'));
    assert.ok(clean('<img src="img/f.png">').includes('src="img/f.png"'));
    assert.ok(clean('<img src="/a\\b.png">').includes('src="/a'));
  } finally {
    await app.close();
  }
});

// --- sanitize.js: reserved ids ---------------------------------------------

test("sanitize strips rigo-prefixed (any case) and reserved app ids only", async () => {
  const app = await createApp();
  try {
    const clean = app.win.RigoSanitizer.clean;
    for (const id of ["editor", "Editor", "previewContent", "PREVIEWCONTENT", "fsModal", "docTabs",
      "RigoSanitizer", "rigo-x", "RIGO", "statsModal", "saveStatus", "zenHud"]) {
      const out = clean(`<p id="${id}">x</p>`);
      assert.ok(!out.includes(`id="${id}"`), `id ${id} must be stripped: ${out}`);
    }
    for (const id of ["cap1", "my-heading", "section-2"]) {
      const out = clean(`<p id="${id}">x</p>`);
      assert.ok(out.includes(`id="${id}"`), `id ${id} must be kept: ${out}`);
    }
  } finally {
    await app.close();
  }
});

// --- livepreview: remote images + copy button ------------------------------

test("remote http(s) preview images become offline placeholders", () =>
  withDoc(
    "![remota](https://example.com/f.png)\n\n![remota2](http://example.com/g.png)\n\n" +
    "![data](data:image/png;base64,iVBORw0KGgo=)\n\n![locale](img/f.png)\n",
    (app) => {
      const imgs = [...app.document.querySelectorAll("#previewContent img")];
      assert.equal(imgs.length, 4);
      for (const remote of imgs.slice(0, 2)) {
        assert.ok(remote.classList.contains("img-missing"), "remote image is a placeholder");
        assert.equal(remote.getAttribute("title"), "Immagine remota non caricata (Rigo lavora offline)");
      }
      assert.ok(!imgs[2].classList.contains("img-missing"), "data: images still load under the CSP");
      assert.ok(!imgs[3].classList.contains("img-missing"), "local images are not placeholders");
    }));

test("copy-code button is Italian with aria-label and reports success", () =>
  withDoc("```js\nconst x = 1;\n```\n", async (app) => {
    const btn = app.document.querySelector(".btn-copy-code");
    assert.ok(btn, "copy button exists");
    assert.equal(btn.textContent, "Copia");
    assert.equal(btn.getAttribute("aria-label"), "Copia codice");
    let copied;
    Object.defineProperty(app.win, "isSecureContext", { value: true });
    Object.defineProperty(app.win.navigator, "clipboard", {
      value: { writeText: async (text) => { copied = text; } },
    });
    btn.click();
    await app.flush();
    assert.equal(copied.trim(), "const x = 1;");
    assert.equal(btn.textContent, "Copiato!");
  }));

// --- outline: keyboard + h5/h6 ---------------------------------------------

test("outline items are buttons activatable with Enter, levels 5 and 6 styled", () =>
  withDoc("# Uno\n\n##### Cinque\n\n###### Sei\n", (app) => {
    const items = [...app.document.querySelectorAll("#outlineList .outline-item")];
    assert.deepEqual(items.map((n) => n.textContent), ["Uno", "Cinque", "Sei"]);
    assert.ok(items.every((n) => n.tagName === "BUTTON"), "items are native buttons");
    assert.ok(items[1].classList.contains("level-5"));
    assert.ok(items[2].classList.contains("level-6"));
    app.editor.setSelectionRange(0, 0);
    items[1].dispatchEvent(new app.win.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    assert.equal(app.editor.selectionStart, app.value().indexOf("##### Cinque"));
  }));

// --- typewriter: startup preference -----------------------------------------

for (const reducedMotion of [false, true]) {
  for (const [setting, enabled] of [[undefined, false], ["0", false], ["1", true]]) {
    test(`typewriter startup: setting=${setting}, reduced motion=${reducedMotion}`, async () => {
      const app = await createApp({ typewriterSetting: setting, reducedMotion });
      try {
        assert.equal(app.win.typewriter.enabled, enabled);
        assert.equal(app.document.body.classList.contains("typewriter-active"), enabled);
        assert.equal(app.document.getElementById("btnTypewriter").classList.contains("active"), enabled);
        assert.equal(app.document.getElementById("typewriterLabel").textContent, enabled ? "Typewriter" : "Typewriter: Off");
        assert.equal(app.document.getElementById("statusTypewriterIndicator").textContent, enabled ? "Typewriter: Centrato" : "Typewriter: Spento");
        assert.equal(app.win.TypewriterEngine.prefersReducedMotion(), reducedMotion);
      } finally {
        await app.close();
      }
    });
  }
}

test("typewriter button and Ctrl+T toggle and persist the preference", async () => {
  const app = await createApp();
  try {
    app.document.getElementById("btnTypewriter").click();
    assert.equal(app.win.typewriter.enabled, true);
    assert.equal(app.win.localStorage.getItem("rigo.typewriter"), "1");
    app.editor.dispatchEvent(new app.win.KeyboardEvent("keydown", { key: "t", ctrlKey: true, bubbles: true, cancelable: true }));
    assert.equal(app.win.typewriter.enabled, false);
    assert.equal(app.win.localStorage.getItem("rigo.typewriter"), "0");
  } finally {
    await app.close();
  }
});

// --- app.js: file_too_large UI ----------------------------------------------

test("opening a file_too_large document shows the Italian size message", async () => {
  const app = await createApp();
  try {
    app.routes["GET /api/file"] = () =>
      jsonResponse({ success: false, error: "file_too_large", message: "too large" }, 413);
    app.emitSse("/docs/big.md");
    await app.flush();
    assert.ok(
      app.alertMessages.some((m) => m.includes("32 MiB")),
      `expected a clear Italian size alert, got ${JSON.stringify(app.alertMessages)}`);
  } finally {
    await app.close();
  }
});

// --- app.js: PDF loss counters ----------------------------------------------

test("PDF export warns in Italian when the backend reports dropped chars/images", async () => {
  const app = await createApp();
  try {
    app.routes["POST /api/export/pdf"] = () => ({
      ok: true,
      status: 200,
      headers: {
        get: (name) => (name === "X-Rigo-Pdf-Dropped-Chars" ? "3"
          : name === "X-Rigo-Pdf-Images" ? "2" : null),
      },
      blob: async () => ({ type: "application/pdf" }),
      json: async () => { throw new Error("not json"); },
      text: async () => "",
    });
    app.win.URL.createObjectURL = () => "blob:fake";
    app.win.URL.revokeObjectURL = () => {};
    app.click("actionExportPdf");
    await app.flush();
    assert.ok(
      app.alertMessages.some((m) => m.includes("caratteri non supportati") && m.includes("Stampa → Salva come PDF")),
      `expected the fidelity warning, got ${JSON.stringify(app.alertMessages)}`);
  } finally {
    await app.close();
  }
});

// --- sanitize.js: reserved id list stays in sync with index.html -----------

test("every id in index.html is reserved by the sanitizer", () => {
  const fs = require("node:fs");
  const path = require("node:path");
  const root = path.join(__dirname, "..", "..", "web");
  const html = fs.readFileSync(path.join(root, "index.html"), "utf8");
  const src = fs.readFileSync(path.join(root, "static", "js", "sanitize.js"), "utf8");
  const listMatch = src.match(/RESERVED_ID_LIST = \(([\s\S]*?)\)\.split/);
  assert.ok(listMatch, "RESERVED_ID_LIST not found in sanitize.js");
  const reserved = new Set(
    listMatch[1].replace(/["+\s]+/g, " ").trim().split(" ").map((s) => s.toLowerCase())
  );
  const ids = [...html.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1]);
  assert.ok(ids.length > 50);
  const missing = ids.filter((id) => !reserved.has(id.toLowerCase()) && !/^rigo/i.test(id));
  assert.deepEqual(missing, [], "add these index.html ids to RESERVED_ID_LIST in sanitize.js");
});
