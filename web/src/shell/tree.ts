// The document tree. One request brings what is open and the level below it,
// so unfolding draws at once and only checks with the server afterwards.
import {escapeHtml} from "siyuan/util/escape";
import {unicode2Emoji, openEmojiPanel} from "siyuan/emoji";
import {MenuItem} from "siyuan/menus/Menu";
import {Dialog} from "siyuan/dialog";
import {confirmDialog} from "siyuan/dialog/confirmDialog";
import {showMessage} from "siyuan/dialog/message";
import {writeText} from "siyuan/protyle/util/compatibility";
import {Constants} from "siyuan/constants";
import {api, state} from "./state";

interface Node {
    id: string;
    title: string;
    icon: string;
    path: string;
    notebook: string;
    children: number;
}

interface Notebook {
    id: string;
    name: string;
    icon: string;
}

let host: HTMLElement;
let focused: string | undefined; // a document, or "box:" and a notebook
const expanded = new Set<string>(JSON.parse(localStorage.getItem("tree-open") || "[]"));
let notebooks: Notebook[] = [];
// Children by what holds them: "box:" and a notebook, or a document.
let lists = new Map<string, Node[]>();

const fail = (error: unknown) => showMessage((error as Error).message, 6000, "error");

const toggle = (id: string, on: boolean) => {
    expanded[on ? "add" : "delete"](id);
    localStorage.setItem("tree-open", JSON.stringify([...expanded]));
};

const icon = (value: string, fallback: string) => value ? unicode2Emoji(value, "", true) :
    `<svg><use xlink:href="#${fallback}"></use></svg>`;

const row = (item: {id: string, title: string, icon: string, notebook: string, children: number}, depth: number, box: boolean) => {
    const open = expanded.has(box ? "box:" + item.id : item.id);
    return `<li class="tree-row${(box ? "box:" : "") + item.id === focused ? " tree-row--focus" : ""}" draggable="${!box}" data-id="${item.id}" data-notebook="${item.notebook}" data-box="${box}" style="--depth:${depth}">
<span class="tree-arrow${item.children ? "" : " tree-arrow--none"}${open ? " tree-arrow--open" : ""}" data-arrow><svg><use xlink:href="#iconRight"></use></svg></span>
<span class="tree-icon" data-icon>${icon(item.icon, box ? "iconFilesRoot" : item.children ? "iconFolder" : "iconFile")}</span>
<span class="tree-text">${escapeHtml(item.title)}</span>
<span class="tree-add" data-add title="新建子文档"><svg><use xlink:href="#iconAdd"></use></svg></span></li>`;
};

// A folder whose children have not arrived yet shows open and empty until they do.
const rows = (key: string, depth: number): string => (lists.get(key) || []).map(item =>
    row(item, depth, false) + (item.children && expanded.has(item.id) ? rows(item.id, depth + 1) : "")).join("");

const rowFor = (id: string) => host.querySelector(`[data-box="false"][data-id="${id}"]`);

const nodeOf = (id: string) => {
    for (const list of lists.values()) {
        const found = list.find(item => item.id === id);
        if (found) {
            return found;
        }
    }
};

/** What the tree knows of a document, to open it without asking the server. */
const docOf = (id: string) => {
    const node = nodeOf(id);
    return node && {title: node.title, icon: node.icon, notebook: node.notebook};
};

// "/a/b/c.sy" lists the documents from the notebook down: a, b, c.
const idsOf = (path: string) => path.replace(/\.sy$/, "").split("/").filter(Boolean);

let shown = "";
/** Draws the tree from what has been loaded, without asking the server. */
const draw = () => {
    const html = notebooks.length ? `<ul>${notebooks.map(box =>
        row({id: box.id, title: box.name, icon: box.icon, notebook: box.id, children: 1}, 0, true) +
        (expanded.has("box:" + box.id) ? rows("box:" + box.id, 1) : "")).join("")}</ul>` :
        '<div class="empty-tip">还没有笔记本。<br>点上方的“+”新建，或在设置里导入思源笔记。</div>';
    if (html === shown) {
        return;
    }
    shown = html;
    const top = host.scrollTop;
    host.innerHTML = html;
    host.scrollTop = top;
};

let drawing = 0;
export const refreshTree = async () => {
    const turn = ++drawing;
    try {
        const view = await api<{notebooks: Notebook[], lists: Record<string, Node[]>}>("tree/view", {open: [...expanded]});
        if (turn !== drawing) {
            return; // a newer refresh is on its way
        }
        notebooks = view.notebooks;
        window.siyuan.notebooks = notebooks as any;
        lists = new Map(Object.entries(view.lists));
        draw();
    } catch (error) {
        fail(error);
    }
};

export const focusDoc = async (id: string | undefined) => {
    focused = id;
    host.querySelectorAll(".tree-row--focus").forEach(item => item.classList.remove("tree-row--focus"));
    if (id) {
        (id.startsWith("box:") ? host.querySelector(`[data-box="true"][data-id="${id.slice(4)}"]`) : rowFor(id))?.classList.add("tree-row--focus");
    }
};

/** Where a document is. The path an editor or the server gave saves a question. */
const placeOf = async (id: string, where?: {notebook?: string, path?: string}): Promise<{notebook: string, ids: string[]}> => {
    const ids = where?.path ? idsOf(where.path) : [];
    return where?.notebook && ids.at(-1) === id ? {notebook: where.notebook, ids} : api("tree/ancestors", {id});
};

/** Unfolds the tree down to a document and scrolls to it. */
export const locate = async (id: string, where?: {notebook?: string, path?: string}) => {
    try {
        const at = await placeOf(id, where);
        ["box:" + at.notebook, ...at.ids.slice(0, -1)].forEach((item: string) => toggle(item, true));
        focused = id;
        draw(); // at once, as far as the tree is loaded
        const there = rowFor(id);
        there?.scrollIntoView({block: "center"});
        await refreshTree();
        if (!there) {
            rowFor(id)?.scrollIntoView({block: "center"});
        }
    } catch (error) {
        fail(error);
    }
};

export const ask = (title: string, value = "", confirm = "确定") => new Promise<string | undefined>(resolve => {
    let answer: string | undefined;
    const dialog = new Dialog({
        title,
        width: "420px",
        content: `<div class="b3-dialog__content"><input class="b3-text-field fn__block"></div>
<div class="b3-dialog__action"><button class="b3-button b3-button--cancel">取消</button><div class="fn__space"></div><button class="b3-button b3-button--text">${confirm}</button></div>`,
        destroyCallback: () => resolve(answer),
    });
    const input = dialog.element.querySelector("input");
    const [cancel, ok] = Array.from(dialog.element.querySelectorAll("button"));
    const done = () => {
        answer = input.value.trim();
        dialog.destroy();
    };
    input.value = value;
    input.focus();
    input.select();
    input.addEventListener("keydown", event => {
        if (event.key === "Enter" && !event.isComposing) {
            event.preventDefault();
            done();
        }
    });
    ok.addEventListener("click", done);
    cancel.addEventListener("click", () => dialog.destroy());
});

export const newDoc = async (notebook?: string, parent = "") => {
    try {
        if (!notebook && focused?.startsWith("box:")) {
            notebook = focused.slice(4);
        } else if (!notebook) {
            // Next to the document being edited.
            const current = state.current()?.protyle;
            const at = current ? await placeOf(current.block.rootID, {notebook: current.notebookId, path: current.path}) : undefined;
            notebook = at?.notebook || notebooks[0]?.id;
            parent = at?.ids.at(-2) || "";
        }
        if (!notebook) {
            notebook = (await api("notebook/createNotebook", {name: "我的笔记"})).id;
        }
        const title = "未命名";
        const made = await api("filetree/createDocByParent", {
            notebook, parentID: parent, id: Lute.NewNodeID(), title: {format: "plain", text: title}, markdown: "",
        });
        // New documents go last. Shown so at once; the server's own answer follows.
        const key = parent || "box:" + notebook;
        if (lists.has(key)) {
            lists.set(key, [...lists.get(key), {id: made.id, title, icon: "", path: made.document.path, notebook, children: 0}]);
            const above = nodeOf(parent);
            if (above) {
                above.children++;
            }
        }
        await Promise.all([
            // The editor selects the title of a new document, ready to be typed over.
            state.open({id: made.id, doc: {title, icon: "", notebook}, action: [Constants.CB_GET_CONTEXT, Constants.CB_GET_OPENNEW]}),
            locate(made.id, {notebook, path: made.document.path}),
        ]);
    } catch (error) {
        fail(error);
    }
};

export const newNotebook = async () => {
    const name = await ask("新建笔记本", "", "新建");
    if (name) {
        try {
            const box = await api("notebook/createNotebook", {name});
            toggle("box:" + box.id, true);
            await refreshTree();
        } catch (error) {
            fail(error);
        }
    }
};

const pathOf = async (id: string) => {
    const at = await api("tree/ancestors", {id});
    return {notebook: at.notebook, path: `/${at.ids.join("/")}.sy`};
};

export const renameDoc = async (id: string, old: string) => {
    const title = await ask("重命名", old);
    if (title && title !== old) {
        try {
            await api("filetree/renameDoc", {...await pathOf(id), title});
        } catch (error) {
            fail(error);
        }
    }
};

const menu = (element: HTMLElement, x: number, y: number) => {
    const {id, notebook, box} = element.dataset;
    const title = element.querySelector(".tree-text").textContent;
    const isBox = box === "true";
    const items = window.siyuan.menus.menu;
    items.remove();
    const add = (label: string, iconName: string, click: () => void, warn = false) =>
        items.append(new MenuItem({label, icon: iconName, click, warning: warn} as any).element);
    add(isBox ? "新建文档" : "新建子文档", "iconFile", () => void newDoc(notebook, isBox ? "" : id));
    if (isBox) {
        add("重命名", "iconEdit", async () => {
            const name = await ask("重命名笔记本", title);
            if (name && name !== title) {
                api("notebook/renameNotebook", {notebook: id, name}).catch(fail);
            }
        });
        items.append(new MenuItem({type: "separator"} as any).element);
        add("删除笔记本", "iconTrashcan", () => confirmDialog({title: "删除笔记本", text:
            `确定删除 <b>${escapeHtml(title)}</b> 和里面的所有文档吗？<div class="fn__hr"></div>文件会移到笔记目录的 trash 文件夹，不会立刻从磁盘清除。`,
            confirm: () => void api("notebook/removeNotebook", {notebook: id}).catch(fail)}), true);
    } else {
        add("重命名", "iconEdit", () => void renameDoc(id, title));
        add("复制引用", "iconRef", () => writeText(`((${id} '${title}'))`));
        items.append(new MenuItem({type: "separator"} as any).element);
        add("删除", "iconTrashcan", async () => {
            const kids = element.querySelector(".tree-arrow--none") ? "" : "以及它的所有子文档";
            confirmDialog({title: "删除文档", text: `确定删除 <b>${escapeHtml(title)}</b>${kids}吗？<div class="fn__hr"></div>文件会移到笔记目录的 trash 文件夹，不会立刻从磁盘清除。`,
                confirm: async () => {
                    try {
                        await api("filetree/removeDoc", await pathOf(id));
                    } catch (error) {
                        fail(error);
                    }
                }});
        }, true);
    }
    items.popup({x, y});
};

const dropPlace = (event: DragEvent, element: HTMLElement) => {
    const rect = element.getBoundingClientRect();
    const part = (event.clientY - rect.top) / rect.height;
    return element.dataset.box === "true" ? "into" : part < .28 ? "before" : part > .72 ? "after" : "into";
};

export const initTree = (element: HTMLElement) => {
    host = element;
    const rowOf = (event: Event) => (event.target as HTMLElement).closest<HTMLElement>(".tree-row");
    host.addEventListener("click", event => {
        const item = rowOf(event);
        if (!item) {
            return;
        }
        const {id, notebook, box} = item.dataset;
        const target = event.target as HTMLElement;
        if (target.closest("[data-add]")) {
            void newDoc(notebook, box === "true" ? "" : id);
        } else if (target.closest("[data-arrow]") && !target.closest(".tree-arrow--none") || box === "true" && !target.closest("[data-icon]")) {
            const key = box === "true" ? "box:" + id : id;
            toggle(key, !expanded.has(key));
            if (box === "true") {
                void focusDoc(key);
            }
            draw(); // at once, from what is already here
            void refreshTree(); // then the level below, and anything that changed
        } else if (box !== "true" && target.closest("[data-icon]")) {
            const rect = target.getBoundingClientRect();
            openEmojiPanel(id, "doc", {x: rect.left, y: rect.bottom, h: rect.height, w: rect.width} as any);
        } else if (box !== "true") {
            void focusDoc(id);
            void state.open({id, doc: docOf(id)});
        }
    });
    host.addEventListener("contextmenu", event => {
        const item = rowOf(event);
        if (item) {
            event.preventDefault();
            event.stopPropagation();
            menu(item, event.clientX, event.clientY);
        }
    });
    let dragged: HTMLElement | undefined;
    const clear = () => host.querySelectorAll("[data-drop]").forEach(item => item.removeAttribute("data-drop"));
    host.addEventListener("dragstart", event => {
        dragged = rowOf(event);
        event.dataTransfer.effectAllowed = "move";
        event.dataTransfer.setData("application/x-happynote-doc", dragged?.dataset.id || "");
    });
    host.addEventListener("dragover", event => {
        const over = rowOf(event);
        clear();
        if (dragged && over && over !== dragged) {
            event.preventDefault();
            over.dataset.drop = dropPlace(event, over);
        }
    });
    host.addEventListener("dragleave", clear);
    host.addEventListener("dragend", () => {
        clear();
        dragged = undefined;
    });
    host.addEventListener("drop", async event => {
        const over = rowOf(event);
        clear();
        if (!dragged || !over || over === dragged) {
            return;
        }
        event.preventDefault();
        const id = dragged.dataset.id;
        const place = dropPlace(event, over);
        const notebook = over.dataset.notebook;
        try {
            if (place === "into") {
                const parent = over.dataset.box === "true" ? "" : over.dataset.id;
                await api("tree/move", {id, notebook, parent, index: -1});
                toggle(parent || "box:" + notebook, true);
            } else {
                const at = await api("tree/ancestors", {id: over.dataset.id});
                const parent = at.ids.at(-2) || "";
                const siblings = (await api<Node[]>("tree/children", {notebook, parent})).map(item => item.id).filter(item => item !== id);
                await api("tree/move", {id, notebook, parent, index: siblings.indexOf(over.dataset.id) + (place === "after" ? 1 : 0)});
            }
            await refreshTree();
        } catch (error) {
            fail(error);
        }
    });
    return refreshTree();
};
