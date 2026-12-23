// Style guard (run by `npm run lint`): keeps every stylesheet on the design tokens.
//   - frame thickness comes from --border-width, focus from --focus-width (one frame, never a second ring)
//   - no colour literals outside styles/tokens.css
//   - scrollbars are styled in ONE place (styles/scrollbar.css), the only exception being declared there
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const src = join(fileURLToPath(new URL(".", import.meta.url)), "..", "src");

const cssFiles = (dir) =>
  readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) return cssFiles(p);
    return p.endsWith(".css") ? [p] : [];
  });

/**
 * Strips `url(...)` payloads cleanly (respecting single/double quotes and parentheses inside
 * inline data URIs such as SVG data URLs) so semicolons or `#hex` fragments inside URLs never
 * break declaration splitting or trigger false-positive colour literal violations.
 */
function stripCssUrls(input) {
  let out = "";
  let i = 0;
  while (i < input.length) {
    if (
      (input[i] === "u" || input[i] === "U") &&
      input.slice(i, i + 4).toLowerCase() === "url("
    ) {
      let depth = 1;
      let quote = "";
      let j = i + 4;
      while (j < input.length && depth > 0) {
        const ch = input[j];
        if (quote) {
          if (ch === "\\" && j + 1 < input.length) {
            j += 2;
            continue;
          }
          if (ch === quote) quote = "";
        } else if (ch === "'" || ch === '"') {
          quote = ch;
        } else if (ch === "(") {
          depth++;
        } else if (ch === ")") {
          depth--;
        }
        j++;
      }
      out += "url()";
      i = j;
      continue;
    }
    out += input[i];
    i++;
  }
  return out;
}

const files = cssFiles(src).map((p) => ({
  file: relative(src, p).replaceAll("\\", "/"),
  text: stripCssUrls(readFileSync(p, "utf8").replace(/\/\*[\s\S]*?\*\//g, "")),
}));

const declarations = (list) =>
  list.flatMap(({ file, text }) =>
    text
      .split(/[;{}]/)
      .map((d) => d.trim())
      .filter((d) => /^[a-z-]+\s*:/.test(d))
      .map((d) => ({ file, d }))
  );

const problems = [];
const report = (rule, items) => items.forEach((x) => problems.push(`${rule}: ${x.file}: ${x.d}`));

// A guard that parses nothing would pass for the wrong reason.
const all = declarations(files);
if (files.length < 10 || all.length < 500) {
  problems.push(`sanity: parsed only ${files.length} files / ${all.length} declarations`);
}

const nonToken = declarations(files.filter((f) => f.file !== "styles/tokens.css"));

report(
  "border width must use var(--border-width)",
  nonToken.filter(
    ({ d }) =>
      /^border(-top|-right|-bottom|-left)?\s*:\s*[0-9.]+px/.test(d) &&
      !/^border-(left|bottom)\s*:\s*2px/.test(d)
  )
);
report(
  "only state/quote indicators may be 2px (selected-row bar, tab underline, markdown quote bar)",
  nonToken.filter(
    ({ d }) =>
      /^border(-top|-right|-bottom|-left)?\s*:\s*2px/.test(d) &&
      !/^border-(left|bottom)\s*:\s*2px solid (transparent|var\(--border-default\))$/.test(d)
  )
);
report(
  "focus must be one --focus-width frame (no wide outline, no positive offset, no ring shadow)",
  nonToken.filter(
    ({ d }) =>
      /^outline\s*:\s*[2-9][0-9.]*px/.test(d) ||
      /^outline-offset\s*:\s*[0-9.]+px/.test(d) ||
      /^box-shadow\s*:\s*0 0 0 [0-9.]+px var\(--border-focus\)/.test(d)
  )
);
report(
  "colour literal outside tokens.css (use a token)",
  nonToken.filter(({ d }) => /#[0-9a-fA-F]{3,8}\b|\b(?:rgb|hsl|oklch|lab|lch)a?\(/.test(d))
);
report(
  "hardcoded px font-size outside tokens.css (use a --type-* or --text-* token)",
  nonToken.filter(({ d }) => /^font-size\s*:\s*[0-9.]+px\b/.test(d))
);
report(
  "dialog/modal width must use a --dialog-width-* token",
  nonToken.filter(({ d }) => /^width\s*:\s*min\(\s*[0-9.]+px\b/.test(d))
);
report(
  "scrollbar styling belongs in styles/scrollbar.css",
  nonToken.filter(
    ({ file, d }) =>
      file !== "styles/scrollbar.css" && /^scrollbar-(width|color|gutter)\s*:/.test(d) && !/scrollbar-gutter/.test(d)
  )
);
report(
  "::-webkit-scrollbar belongs in styles/scrollbar.css",
  files
    .filter((f) => f.file !== "styles/scrollbar.css" && /::-webkit-scrollbar/.test(f.text))
    .map((f) => ({ file: f.file, d: "::-webkit-scrollbar" }))
);

const sheets=files.map(f=>f.text).join("\n")
const defined=new Set(Array.from(sheets.matchAll(/(--[\w-]+)\s*:/g),m=>m[1]))
for(const {file,text} of files.filter(f=>f.file.endsWith("/EditorView.css"))){
 for(const [,token] of text.matchAll(/var\(\s*(--[\w-]+)\s*\)/g)){
 if(!defined.has(token))problems.push(file+" undefined "+token)
 }
}
const inspector=readFileSync(join(src,"features/editor/components/ContextInspector.tsx"),"utf8")
const classes=new Set(Array.from(sheets.matchAll(/\.(editor-[\w-]+)/g),m=>m[1]))
for(const [,names] of inspector.matchAll(/className="([^"]+)"/g)){
 if(names.startsWith("editor-")&&!names.split(/\s+/).some(name=>classes.has(name)))problems.push("ContextInspector missing ."+names)
}
if (problems.length) {
  console.error(`check-styles: ${problems.length} problem(s)\n  ` + problems.join("\n  "));
  process.exit(1);
}
console.log(`check-styles: ok (${files.length} stylesheets, ${all.length} declarations)`);
