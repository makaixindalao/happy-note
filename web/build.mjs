// Bundles the notes UI around SiYuan's editor. The vendored source is never
// edited: modules this app does not need are replaced here, at build time.
import {build, context} from "esbuild";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import {fileURLToPath} from "node:url";
import zlib from "node:zlib";
import * as sass from "sass";

const here = path.dirname(fileURLToPath(import.meta.url));
const vendor = path.join(here, "vendor/siyuan/src");
const overrides = path.join(here, "src/overrides");
const out = path.join(here, "dist");
const watch = process.argv.includes("--watch");
const dev = watch || process.argv.includes("--dev");
const flags = {BROWSER: true, MOBILE: false};

// Folders and files replaced by empty stand-ins, unless src/overrides has one.
const dropped = [
    "ai/", "asset/", "boot/", "business/", "card/", "command/", "config/", "datePicker/", "history/", "layout/",
    "markdown/", "mobile/", "onboarding/", "plugin/", "quicklook/", "search/", "sync/", "template/", "window/",
    "protyle/render/av/", "protyle/render/listMindmap/", "protyle/export/", "protyle/util/RecordMedia",
];

// Self-contained modules inside dropped folders that the editor still needs.
const kept = new Set([
    "asset/html.ts", "plugin/EventBus.ts", "plugin/EventBusCore.ts", "plugin/toolbarItem.ts", "plugin/Menu.ts", "config/setting/pending.ts",
    "layout/getTopBarHeight.ts", "config/entryVisibility/catalog.ts", "config/entryVisibility/order.ts", "boot/globalEvent/mousemove.ts",
    "boot/globalEvent/dragover.ts", "boot/globalEvent/click.ts", "boot/startupRead.ts", "asset/renderAssets.ts", "asset/previewPath.ts",
    "protyle/render/av/richText.ts", "protyle/render/av/richTextValue.ts", "protyle/render/av/host.ts", "layout/dock/docTree/rowData.ts",
]);

// Functions of dropped modules whose result the editor uses.
const answers = {
    cleanListMindmapHTML: "html => html",
    compactAVCellOperations: "operations => operations",
    flashcardDocumentTreeMenuItems: "() => []",
    flashcardCreationMenu: "() => ({ignore: true})",
    getAVSelectedCells: "() => []",
    getAVSelectedItemIDs: "() => []",
    getAVSelectedItemPoints: "() => []",
    getAVSelectedTableCells: "() => []",
    getAVCellData: "() => []",
    getCellText: "() => ''",
    getImageOCRStatus: "async () => undefined",
    getImageOCRResult: "async () => undefined",
    getImageOCRAvailability: "() => ({text: false, local: false, ai: false})",
    getCloudURL: "() => ''",
    bindMobileMenuKeyboard: "() => () => undefined",
    getLiteSlashMenuHTML: "() => ''",
    bindBottomSheetDialog: "() => () => {}",
    guardTemplateHTTPRequest: "() => ({signal: undefined, cancel() {}, dispose() {}})",
};

// Small changes to vendored files, made while building. Each text must occur
// exactly once, so an update of SiYuan cannot silently undo one.
const patches = {
    // SiYuan's version number means nothing to users of this app.
    "dialog/message.ts": [
        [" + (type === \"error\" ? \" v\" + Constants.SIYUAN_VERSION : \"\")", ""],
    ],
    // Picking a target document uses the shell's own search.
    "util/pathName.ts": [
        ["export const movePathTo = (options: {", "export const movePathTo = (options: any) => pickDocument(options);\nexport const siyuanMovePathTo = (options: {"],
        ["import {toggleMenu} from \"../menus/menuToggle\";", "import {toggleMenu} from \"../menus/menuToggle\";\nimport {pickDocument} from \"shell/search\";"],
    ],
    // A document set to open at its start keeps no reading place, so opening
    // one need not ask the server for that setting before loading it.
    "protyle/scroll/docPosition.ts": [
        ["const response = await fetchSyncPost(\"/api/attr/getBlockAttrs\", {id: rootId});", "const response: any = {code: 0, data: {}};"],
    ],
    "protyle/scroll/saveScroll.ts": [
        ["    window.siyuan.storage[Constants.LOCAL_FILEPOSITION][protyle.block.rootID] = attr;\n",
            "    if (protyle.wysiwyg.element.getAttribute(Constants.CUSTOM_SY_RESTORE_DOC_POSITION) === \"false\") {\n" +
            "        delete window.siyuan.storage[Constants.LOCAL_FILEPOSITION][protyle.block.rootID];\n" +
            "    } else {\n" +
            "        window.siyuan.storage[Constants.LOCAL_FILEPOSITION][protyle.block.rootID] = attr;\n" +
            "    }\n"],
    ],
    // Custom text colours cannot be set here, so there are none to ask for.
    "protyle/toolbar/inlineStyle.ts": [
        ["const response = await fetchSyncPost(\"/api/storage/getInlineStyles\");", "const response: any = {code: 0, data: null};"],
    ],
    // While typing, the focus is on the whole text rather than on one block, so
    // the original never put the caret back.
    "protyle/util/reload.ts": [
        ["        getContenteditableElement(block) !== active)) {", "        !getContenteditableElement(block) || getContenteditableElement(block) !== active && active !== editor)) {"],
        ["getSelectionOffset(active, undefined, range);", "getSelectionOffset(inTitle ? active : getContenteditableElement(block), undefined, range);"],
    ],
    // Document titles are plain text: no second editor and no extra request.
    "protyle/header/Title.ts": [
        ["    private async loadSource() {\n", "    private async loadSource(): Promise<void> {\n        return;\n"],
        ["        return !this.richEditor && !!this.protyle.block?.rootID;", "        return false;"],
        ["            if (!this.richEditor) {\n                return;\n            }\n            await this.openEditorWithSelection", "            await this.openEditorWithSelection"],
    ],
};
const patched = new Set();
const patch = (file, code) => {
    for (const [from, to] of patches[rel(file)] || []) {
        if (code.split(from).length !== 2) {
            throw new Error(`patch for ${rel(file)} no longer fits: ${from.trim()}`);
        }
        code = code.replace(from, () => to);
        patched.add(rel(file));
    }
    return code;
};

const rel = (file) => path.relative(vendor, file).replaceAll("\\", "/");

// SiYuan selects platform code with "/// #if" comments.
const ifdef = (code) => {
    const stack = [];
    return code.split(/\r?\n/).map(line => {
        const m = line.match(/^\s*\/\/\/\s*#(if|elif|else|endif)\s*(.*)$/);
        if (!m) {
            return stack.every(s => s.on) ? line : "";
        }
        const test = () => Function(...Object.keys(flags), `return !!(${m[2]})`)(...Object.values(flags));
        const top = stack.at(-1);
        if (!top && m[1] !== "if") {
            return line; // a stray directive is only a comment, as in ifdef-loader
        }
        if (m[1] === "if") {
            const on = test();
            stack.push({on, done: on});
        } else if (m[1] === "elif") {
            top.on = !top.done && test();
            top.done ||= top.on;
        } else if (m[1] === "else") {
            top.on = !top.done;
        } else {
            stack.pop();
        }
        return "";
    }).join("\n");
};

const resolveFile = (base) => [base, base + ".ts", path.join(base, "index.ts")]
    .find(f => fs.existsSync(f) && fs.statSync(f).isFile());

// What a module exports at run time, each with a harmless stand-in for it.
const standIn = (kind, rest) => {
    if (kind === "class") {
        return "class {}";
    }
    const init = /^(?:\s*:\s*[^=]*(?:=>[^=]*)*)?\s*=\s*(.*)$/.exec(rest)?.[1] || "";
    const literal = /^(?:"[^"]*"|'[^']*'|-?[\d.]+|true|false)(?=;|$)/.exec(init);
    const made = /^new (Set|Map|WeakMap|WeakSet|EventTarget)\b/.exec(init);
    return kind === "function" ? "() => {}" : literal ? literal[0] : made ? `new ${made[1]}()` :
        init.startsWith("[") ? "[]" : init.startsWith("{") || kind === "enum" ? "{}" : "() => {}";
};

const exportsOf = (file, seen = new Set()) => {
    const names = new Map();
    if (!file || seen.has(file)) {
        return names;
    }
    seen.add(file);
    const code = ifdef(fs.readFileSync(file, "utf8"));
    for (const m of code.matchAll(/^export\s+(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(function|const|let|var|class|enum)\s*\*?\s+?([\w$]+)(.*)$/gm)) {
        names.set(m[2], answers[m[2]] || standIn(m[1], m[3]));
    }
    for (const m of code.matchAll(/^export\s*\{([^}]*)\}/gm)) {
        m[1].split(",").map(s => s.trim()).filter(s => s && !s.startsWith("type ")).forEach(s => names.set(s.split(/\s+as\s+/).at(-1), "() => {}"));
    }
    for (const m of code.matchAll(/^export\s*\*\s*from\s*["']([^"']+)["']/gm)) {
        exportsOf(resolveFile(path.resolve(path.dirname(file), m[1])), seen).forEach((v, n) => names.set(n, v));
    }
    return names;
};

const standIns = (names) => [...names].map(([name, value]) => `export const ${name} = ${value};`).join("\n");

const stubbed = new Set();
const stub = (file) => {
    stubbed.add(rel(file));
    return standIns(exportsOf(file)) || "export {};";
};

// An override only writes what matters; its other exports become stand-ins.
const override = (file) => {
    const own = exportsOf(file);
    const missing = [...exportsOf(path.join(vendor, path.relative(overrides, file)))].filter(([name]) => !own.has(name));
    return fs.readFileSync(file, "utf8") + "\n" + standIns(missing).replaceAll("() => {}", "(): any => undefined");
};

const siyuan = {
    name: "siyuan",
    setup(b) {
        b.onResolve({filter: /^electron$|^@electron\/remote$/}, () => ({path: "electron", namespace: "none"}));
        b.onLoad({filter: /.*/, namespace: "none"}, () => ({contents: "module.exports = {}"}));
        b.onResolve({filter: /^shell\//}, a => ({path: resolveFile(path.join(here, "src", a.path))}));
        b.onResolve({filter: /^siyuan\//}, a => {
            const file = resolveFile(path.join(vendor, a.path.slice(7)));
            if (!file) {
                return {errors: [{text: `no such module: ${a.path}`}]};
            }
            const own = path.join(overrides, path.relative(vendor, file));
            return {path: fs.existsSync(own) ? own : file};
        });
        b.onResolve({filter: /^\./}, a => {
            // Overrides import relative to the vendored file they stand in for.
            const from = a.importer.startsWith(overrides)
                ? path.join(vendor, path.relative(overrides, path.dirname(a.importer))) : a.resolveDir;
            if (!from.startsWith(vendor)) {
                return;
            }
            const file = resolveFile(path.resolve(from, a.path));
            if (!file || !file.startsWith(vendor)) {
                return;
            }
            const own = path.join(overrides, path.relative(vendor, file));
            if (fs.existsSync(own) && own !== a.importer) {
                return {path: own};
            }
            return !kept.has(rel(file)) && dropped.some(d => rel(file).startsWith(d)) ? {path: file, namespace: "stub"} : {path: file};
        });
        b.onLoad({filter: /.*/, namespace: "stub"}, a => ({contents: stub(a.path), loader: "js"}));
        b.onLoad({filter: /\.ts$/}, a => ({contents: a.path.startsWith(overrides) ? override(a.path) : patch(a.path, ifdef(fs.readFileSync(a.path, "utf8"))), loader: "ts"}));
    },
};

const styles = () => {
    const css = sass.compile(path.join(here, "src/app.scss"), {
        style: "compressed", loadPaths: [path.join(here, "vendor/siyuan/src/assets/scss")], silenceDeprecations: ["import"],
    }).css;
    fs.writeFileSync(path.join(out, "app.css"), css);
};

const copy = () => {
    const from = path.join(here, "vendor/siyuan");
    fs.copyFileSync(path.join(here, "src/index.html"), path.join(out, "index.html"));
    fs.cpSync(path.join(from, "stage"), path.join(out, "stage"), {recursive: true});
    const langs = path.join(from, "appearance/langs");
    fs.cpSync(path.join(from, "appearance"), path.join(out, "appearance"), {recursive: true, filter: file => !file.startsWith(langs)});
    fs.mkdirSync(path.join(out, "appearance/langs"));
    fs.writeFileSync(path.join(out, "appearance/langs/zh-CN.json"),
        fs.readFileSync(path.join(langs, "zh-CN.json"), "utf8").replace(/思源笔记|思源/g, "Happy Note"));
};

fs.rmSync(out, {recursive: true, force: true});
fs.mkdirSync(out, {recursive: true});
const options = {
    entryPoints: {app: path.join(here, "src/main.ts")},
    outdir: out,
    bundle: true,
    minify: !dev,
    // SiYuan redeclares inherited fields; with standard semantics that would clear them.
    tsconfigRaw: {compilerOptions: {useDefineForClassFields: false, experimentalDecorators: true}},
    sourcemap: watch ? "inline" : false,
    format: "iife",
    target: "chrome109",
    logLevel: "warning",
    logLimit: 40,
    metafile: true,
    alias: {path: "path-browserify"},
    plugins: [siyuan],
    define: {SIYUAN_VERSION: '"3.9.0"', NODE_ENV: '"production"', SIYUAN_ORIGIN: '""'},
};
if (watch) {
    const ctx = await context(options);
    await ctx.watch();
} else {
    const result = await build(options);
    fs.writeFileSync(path.join(here, "dist-meta.json"), JSON.stringify(result.metafile));
    const size = fs.statSync(path.join(out, "app.js")).size;
    const inputs = Object.keys(result.metafile.inputs);
    console.log(`app.js ${(size / 1024).toFixed(0)} KB from ${inputs.length} modules, ${stubbed.size} replaced`);
}
styles();
copy();

// Files named with ?v= never change, so browsers may keep them.
const index = path.join(out, "index.html");
fs.writeFileSync(index, fs.readFileSync(index, "utf8").replace(/(?:src|href)="(\/[^"]+)"/g, (all, name) =>
    all.slice(0, -1) + "?v=" + crypto.createHash("sha256").update(fs.readFileSync(path.join(out, name))).digest("hex").slice(0, 12) + '"'));

// Packed copies for browsers on other computers.
if (!dev) {
    for (const name of fs.readdirSync(out, {recursive: true})) {
        const file = path.join(out, name);
        if (/\.(js|css|json|svg|wasm|html)$/.test(name) && fs.statSync(file).size > 4096) {
            const raw = fs.readFileSync(file);
            fs.writeFileSync(file + ".br", zlib.brotliCompressSync(raw, {params: {[zlib.constants.BROTLI_PARAM_QUALITY]: 9, [zlib.constants.BROTLI_PARAM_SIZE_HINT]: raw.length}}));
        }
    }
}
