// Outline and backlinks of the current document.
import {escapeHtml} from "siyuan/util/escape";
import {Constants} from "siyuan/constants";
import {api, state} from "./state";
import {currentId} from "./tabs";

let outline: HTMLElement;
let backlinks: HTMLElement;
let timer = 0;
let turn = 0;

const draw = async () => {
    const id = currentId();
    const now = ++turn;
    if (!id || outline.offsetParent === null) {
        outline.innerHTML = backlinks.innerHTML = "";
        return;
    }
    try {
        const [heads, links] = await Promise.all([
            api<{id: string, name: string, level: number}[]>("outline/getDocOutline", {id}),
            api<any[]>("search/backlinks", {id}),
        ]);
        if (now !== turn) {
            return;
        }
        const top = Math.min(6, ...heads.map(item => item.level));
        outline.innerHTML = heads.map(item =>
            `<li data-id="${item.id}" style="--depth:${item.level - top}" title="${escapeHtml(item.name)}">${escapeHtml(item.name) || "&nbsp;"}</li>`).join("") ||
            '<div class="empty-tip">没有标题</div>';
        const groups = new Map<string, any[]>();
        links.forEach(item => groups.set(item.rootID, [...groups.get(item.rootID) || [], item]));
        backlinks.innerHTML = [...groups.values()].map(items => `<li class="link-doc" data-id="${items[0].rootID}">${items[0].hPath}</li>` +
            items.filter(item => item.id !== item.rootID).map(item => `<li class="link-block" data-id="${item.id}">${item.content || "…"}</li>`).join("")).join("") ||
            '<div class="empty-tip">没有反向链接</div>';
    } catch {
        // The document was just closed or removed; the next change draws again.
    }
};

export const refreshSide = () => {
    clearTimeout(timer);
    timer = window.setTimeout(draw, 250);
};

export const initSide = (outlineList: HTMLElement, backlinkList: HTMLElement) => {
    outline = outlineList;
    backlinks = backlinkList;
    state.refreshSide = refreshSide;
    [outline, backlinks].forEach(list => list.addEventListener("click", event => {
        const id = (event.target as HTMLElement).closest<HTMLElement>("li")?.dataset.id;
        if (id) {
            void state.open({id, action: [Constants.CB_GET_HL, Constants.CB_GET_FOCUS, Constants.CB_GET_CONTEXT]});
        }
    }));
};
