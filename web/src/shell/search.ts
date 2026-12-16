// Full-text search. With nothing typed it lists the documents edited last.
import {Dialog} from "siyuan/dialog";
import {getIconByType} from "siyuan/editor/getIcon";
import {unicode2Emoji} from "siyuan/emoji";
import {escapeHtml} from "siyuan/util/escape";
import {Constants} from "siyuan/constants";
import {api, state} from "./state";
import {currentId} from "./tabs";

let last = "";
let dialog: Dialog | undefined;

// A text field that filters a list, with the arrow keys and Enter.
const runList = (input: HTMLInputElement, list: HTMLElement, find: () => unknown, choose: (item: HTMLElement) => void) => {
    let timer = 0;
    input.addEventListener("input", () => {
        clearTimeout(timer);
        timer = window.setTimeout(find, 80);
    });
    input.addEventListener("keydown", event => {
        if (event.isComposing) {
            return;
        }
        const current = list.querySelector<HTMLElement>(".b3-list-item--focus");
        if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault();
            const next = event.key === "ArrowDown" ? current?.nextElementSibling : current?.previousElementSibling;
            if (next) {
                current.classList.remove("b3-list-item--focus");
                next.classList.add("b3-list-item--focus");
                next.scrollIntoView({block: "nearest"});
            }
        } else if (event.key === "Enter" && current) {
            event.preventDefault();
            choose(current);
        }
    });
    list.addEventListener("click", event => {
        const item = (event.target as HTMLElement).closest<HTMLElement>("li[data-id], li[data-path]");
        if (item) {
            choose(item);
        }
    });
    input.focus();
    input.select();
    void find();
};

export const openSearch = (inDoc = false) => {
    dialog?.destroy();
    const root = inDoc ? currentId() : undefined;
    const selected = getSelection().toString().trim();
    const query = selected && !selected.includes("\n") && selected.length < 64 ? selected : inDoc ? "" : last;
    dialog = new Dialog({
        width: "min(720px, 92vw)",
        height: "min(640px, 80vh)",
        containerClassName: "search-dialog",
        content: `<div class="search-box"><svg><use xlink:href="#iconSearch"></use></svg><input class="b3-text-field" placeholder="${root ? "在当前文档中搜索" : "搜索所有笔记"}" spellcheck="false"></div>
<ul class="search-list b3-list b3-list--background"></ul>
<div class="search-tip">↑↓ 选择　Enter 打开　Esc 关闭　多个词用空格分开</div>`,
        destroyCallback: () => dialog = undefined,
    });
    const input = dialog.element.querySelector("input");
    const list = dialog.element.querySelector<HTMLElement>(".search-list");
    let turn = 0;
    const go = (item: Element | null) => {
        const id = (item as HTMLElement)?.dataset.id;
        if (id) {
            dialog?.destroy();
            void state.open({id, action: [Constants.CB_GET_HL, Constants.CB_GET_FOCUS, Constants.CB_GET_CONTEXT]});
        }
    };
    const find = async () => {
        const now = ++turn;
        if (!root) {
            last = input.value;
        }
        const hits = await api<any[]>("search/blocks", {query: input.value, root, limit: 128}).catch(() => [] as any[]);
        if (now !== turn) {
            return;
        }
        list.innerHTML = hits.map((item, i) => {
            const picture = item.ial.icon ? unicode2Emoji(item.ial.icon, "b3-list-item__graphic", true) :
                `<svg class="b3-list-item__graphic"><use xlink:href="#${getIconByType(item.type)}"></use></svg>`;
            return `<li class="b3-list-item${i ? "" : " b3-list-item--focus"}" data-id="${item.id}">${picture}<div class="search-hit"><div class="search-text">${item.content}</div>${root ? "" : `<div class="search-path">${item.hPath}</div>`}</div></li>`;
        }).join("") || `<div class="empty-tip">${input.value.trim() ? "没有找到" : "输入文字开始搜索"}</div>`;
    };
    input.value = query;
    runList(input, list, find, go);
};

/** Asks for a document, or a notebook when documents are moved. */
export const pickDocument = (options: {
    cb: (path: string[], notebook: string[]) => unknown, paths?: string[], rootIDs?: string[], title?: string,
    range?: Range, restoreFocus?: () => void,
}) => {
    const picker = new Dialog({
        width: "min(640px, 92vw)",
        height: "min(560px, 80vh)",
        containerClassName: "search-dialog",
        content: `<div class="search-box"><svg><use xlink:href="#iconMove"></use></svg><input class="b3-text-field" placeholder="移动到哪里？输入文档名查找" spellcheck="false"></div>
<ul class="search-list b3-list b3-list--background"></ul>
<div class="search-tip">↑↓ 选择　Enter 确定　Esc 取消</div>`,
        destroyCallback: () => options.restoreFocus?.(),
    });
    const input = picker.element.querySelector("input");
    const list = picker.element.querySelector<HTMLElement>(".search-list");
    let turn = 0;
    runList(input, list, async () => {
        const now = ++turn;
        const hits = await api<any[]>("tree/find", {query: input.value, notebooks: !!options.paths, without: options.rootIDs || []}).catch(() => [] as any[]);
        if (now === turn) {
            list.innerHTML = hits.map((item, i) => `<li class="b3-list-item${i ? "" : " b3-list-item--focus"}" data-path="${item.path}" data-notebook="${item.notebook}">${item.icon ?
                unicode2Emoji(item.icon, "b3-list-item__graphic", true) : `<svg class="b3-list-item__graphic"><use xlink:href="#${item.path === "/" ? "iconFilesRoot" : "iconFile"}"></use></svg>`}
<div class="search-hit"><div class="search-text">${escapeHtml(item.title)}</div><div class="search-path">${escapeHtml(item.hPath)}</div></div></li>`).join("") || '<div class="empty-tip">没有找到</div>';
        }
    }, item => {
        picker.destroy();
        void options.cb([item.dataset.path], [item.dataset.notebook]);
    });
};
