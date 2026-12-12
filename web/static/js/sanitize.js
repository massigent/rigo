// Rigo — Markdown HTML Sanitizer
// marked() passes raw HTML through, so a document opened from disk could run
// script in the app origin — and the app origin holds the API token that can
// read/write files. Every rendered document therefore goes through this
// allow-list before it touches the DOM.

(function () {
  "use strict";

  // Tags removed together with their content.
  var DROP_WITH_CONTENT = [
    "script", "style", "iframe", "object", "embed", "link", "meta", "base",
    "form", "noscript", "template", "svg", "math", "textarea", "select",
    "video", "audio", "source", "track", "canvas", "applet", "frame", "frameset",
  ];

  // Tags kept as-is (after attribute filtering).
  var ALLOWED = {
    a: ["href", "title"],
    img: ["src", "alt", "title", "width", "height"],
    input: ["type", "checked"],
    abbr: ["title"],
    ol: ["start"],
    td: ["align", "colspan", "rowspan"],
    th: ["align", "colspan", "rowspan"],
    div: [], p: [], span: [], br: [], hr: [],
    h1: [], h2: [], h3: [], h4: [], h5: [], h6: [],
    strong: [], b: [], em: [], i: [], u: [], s: [], del: [], ins: [],
    mark: [], sub: [], sup: [], small: [], kbd: [], code: [], pre: [],
    blockquote: [], ul: [], li: [], dl: [], dt: [], dd: [],
    table: [], thead: [], tbody: [], tfoot: [], tr: [],
    figure: [], figcaption: [], details: [], summary: [], section: [], article: [],
    ruby: [], rt: [], rp: [], bdi: [], bdo: [], wbr: [], q: [], cite: [], dfn: [], time: [], data: [], var: [], samp: [],
  };

  var GLOBAL_ATTRS = ["title", "class", "lang", "dir", "align", "colspan", "rowspan", "start", "id"];

  // Ids of the host application (web/index.html), compared case-insensitively:
  // a document id must never collide with an app id (getElementById and
  // fragment navigation would otherwise be ambiguous). Keep this list in
  // sync when ids are added to index.html.
  var RESERVED_ID_LIST = (
    "actionExportHtml actionExportPdf actionFullscreen actionHistory actionNew actionOpen actionPrint actionSave actionSaveAs " +
    "btnDraftIgnore btnDraftRecover btnHistoryClose btnHistoryDismiss btnHistoryOpenNew btnHistoryRestore " +
    "draftRecoveryBar draftRecoveryText historyList historyModal historyModalTitle historyPreview historySummary " +
    "actionsMenu audioIcon boxAvgWordLen boxChars boxCharsNoSpaces boxParagraphs boxReadTime boxSentences " +
    "boxSpeakingTime boxWords btnActionsMenu btnAudioToggle btnCloseDrawer btnFocusDim btnFontMenu btnFsCancel " +
    "btnFsClose btnFsConfirm btnFsNewFolder btnFsUp btnModeLive btnModeRaw btnModeSplit btnTableCancel " +
    "btnTableInsert btnThemeMenu btnToggleDrawer btnTypewriter docTabs docTitle docTitleBtn drawerOverlay editor " +
    "editorScrollWrapper fileTree focusBackdrop focusDimLabel fontCurrentLabel fontMenu formattingToolbar " +
    "fsBreadcrumbs fsFileNameInput fsFileNameSection fsFilterInput fsList fsModal fsModalTitle fsSelectedPath " +
    "outlineList panelFiles panelOutline panelRecents previewContent previewPane previewScrollWrapper rawPane " +
    "recentsList saveStatus sideDrawer statReadTime statWords statsModal statsModalClose statsPill statusBar " +
    "statusChars statusCursorPos statusFilePath statusFocusIndicator statusParagraphs statusSentences " +
    "statusTypewriterIndicator tabFiles tabOutline tabRecents tableColsInput tableModal tableRowsInput tbBold " +
    "tbCenter tbH1 tbH2 tbH3 tbItalic tbLink tbOl tbQuote tbTable tbTask tbUl tbUnderline themeCurrentIcon " +
    "themeMenu typewriterLabel workspace workspaceRoot zenHud"
  ).split(" ");
  var RESERVED_IDS = RESERVED_ID_LIST.map(function (id) { return id.toLowerCase(); });

  // Elements nested deeper than this are unwrapped (text kept, tag dropped):
  // the traversal is iterative, so depth cannot overflow the call stack, and
  // the cap keeps a pathological document from producing an arbitrarily deep
  // live DOM either.
  var MAX_DEPTH = 200;

  function escapeHtmlText(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function isDroppedWithContent(tag) {
    return DROP_WITH_CONTENT.indexOf(tag) !== -1;
  }

  function isAllowed(tag) {
    return Object.prototype.hasOwnProperty.call(ALLOWED, tag);
  }

  function cleanUrl(raw, kind) {
    var value = String(raw == null ? "" : raw);
    // Strip control characters that browsers ignore when resolving a scheme
    // ("java\tscript:") before deciding whether the URL is safe.
    value = value.replace(/[\u0000-\u001F\u007F]/g, "").trim();
    if (!value) return null;

    // Scheme-relative ("//host/path") and backslash-led URLs are network
    // references in disguise, and browsers normalise backslashes to slashes
    // ("https:\\host" loads https://host): reject both, plus any backslash
    // before the first "/" of the path. The standalone HTML export carries
    // no CSP, so this filter is its only protection.
    if (value.indexOf("//") === 0 || value.indexOf("\\\\") === 0) return null;
    var firstSlash = value.indexOf("/");
    var head = firstSlash === -1 ? value : value.slice(0, firstSlash);
    if (head.indexOf("\\") !== -1) return null;

    if (kind === "src") {
      if (/^data:image\/(png|jpeg|jpg|gif|webp|avif|bmp);base64,[a-z0-9+/=\s]+$/i.test(value)) {
        return value;
      }
      if (/^(https?:|blob:)/i.test(value)) return value;
      if (/^file:/i.test(value)) return value;
      if (/^(?!#)[^:]*$/.test(value)) return value; // relative path
      return null;
    }

    if (value.charAt(0) === "#") return value;
    if (/^[a-z][a-z0-9+.-]*:/i.test(value)) {
      return /^(https?|mailto|tel|file):/i.test(value) ? value : null;
    }
    return value; // relative link
  }

  // Iterative post-order traversal on an explicit stack: children are
  // cleaned before their parent (they may need dropping even if the parent
  // is unwrapped), but no call-stack depth is consumed, so a document with
  // ~10000 nested elements cannot overflow the stack. Elements deeper than
  // MAX_DEPTH are unwrapped like unknown tags.
  function cleanElement(root) {
    var stack = [{ el: root, depth: 0, visited: false }];
    while (stack.length > 0) {
      var frame = stack.pop();
      var el = frame.el;
      var tag = el.tagName.toLowerCase();

      if (!frame.visited) {
        if (isDroppedWithContent(tag)) {
          el.remove();
          continue;
        }
        stack.push({ el: el, depth: frame.depth, visited: true });
        var kids = Array.prototype.slice.call(el.children);
        for (var k = kids.length - 1; k >= 0; k--) {
          stack.push({ el: kids[k], depth: frame.depth + 1, visited: false });
        }
        continue;
      }

      if (!isAllowed(tag) || frame.depth > MAX_DEPTH) {
        // Unknown tag (custom element, <font>, <marquee>…) or beyond the
        // depth cap: keep the (cleaned) children, drop the tag itself.
        el.replaceWith.apply(el, Array.prototype.slice.call(el.childNodes));
        continue;
      }
      filterAttributes(el, tag);
    }
  }

  function filterAttributes(el, tag) {
    var allowed = ALLOWED[tag];
    var attrs = Array.prototype.slice.call(el.attributes);
    for (var a = 0; a < attrs.length; a++) {
      var name = attrs[a].name.toLowerCase();
      var value = attrs[a].value;

      // Never keep event handlers, inline styles or arbitrary data hooks.
      if (name.indexOf("on") === 0 || name === "style" || name === "srcset" || name === "formaction") {
        el.removeAttribute(attrs[a].name);
        continue;
      }
      if (GLOBAL_ATTRS.indexOf(name) === -1 && allowed.indexOf(name) === -1) {
        el.removeAttribute(attrs[a].name);
        continue;
      }

      if (name === "href") {
        var href = cleanUrl(value, "href");
        if (href === null) el.removeAttribute("href");
        else el.setAttribute("href", href);
      } else if (name === "src") {
        var src = cleanUrl(value, "src");
        if (src === null) el.removeAttribute("src");
        else el.setAttribute("src", src);
      } else if (name === "type") {
        if (tag !== "input" || String(value).toLowerCase() !== "checkbox") {
          el.removeAttribute("type");
        }
      } else if (name === "id") {
        // Keep anchors usable but never let a document collide with app ids:
        // the "rigo" prefix and the reserved app ids compare case-insensitively.
        var lowerId = String(value).toLowerCase();
        if (!/^[A-Za-z][\w:.-]*$/.test(value) || lowerId.indexOf("rigo") === 0 ||
            RESERVED_IDS.indexOf(lowerId) !== -1) {
          el.removeAttribute("id");
        }
      }
    }

    // A document may only render checkboxes, never other form controls.
    if (tag === "input" && String(el.getAttribute("type") || "").toLowerCase() !== "checkbox") {
      el.remove();
    }
  }

  function clean(html) {
    var input = String(html == null ? "" : html);
    if (!input) return "";
    try {
      // DOMParser builds an inert document: no scripts run while parsing.
      var doc = new DOMParser().parseFromString(input, "text/html");
      if (!doc || !doc.body) return "";
      var roots = Array.prototype.slice.call(doc.body.children);
      for (var i = 0; i < roots.length; i++) cleanElement(roots[i]);
      return doc.body.innerHTML;
    } catch (_) {
      // Fail closed: whatever went wrong, the source is shown as escaped
      // text, never as markup.
      return escapeHtmlText(input);
    }
  }

  window.RigoSanitizer = { clean: clean };
})();
