// Open documents.
import {Protyle} from "siyuan/protyle";
import {Constants} from "siyuan/constants";
import {escapeHtml} from "siyuan/util/escape";
import {unicode2Emoji} from "siyuan/emoji";
import {onGet} from "siyuan/protyle/util/onGet";
import {zoomOut} from "siyuan/menus/protyle";
import {highlightById, scrollCenter} from "siyuan/util/highlightById";
import {focusBlock} from "siyuan/protyle/util/selection";
import {saveScroll} from "siyuan/protyle/scroll/saveScroll";
import {showMessage} from "siyuan/dialog/message";
import {fetchPost} from "siyuan/util/fetch";
import {createPushedDocumentReload} from "siyuan/protyle/util/pushedReload";
import {api, OpenRequest, state} from "./state";

interface Tab {
    id: string;
    title: string;
    icon: string;
    notebook: string;
    head: HTMLElement;
    panel: HTMLElement;
    editor?: Protyle;
    /** Loads the document again without disturbing what is being typed. */
    refresh?: () => void;
    used: number;
}

const LIVE = 8; // editors kept in memory; older tabs reload when selected
const MOST = 24; // beyond this, opening a tab closes the one unused for longest
const tabs: Tab[] = [];
let active: Tab | undefined;
let bar: HTMLElement;
let panels: HTMLElement;
let changed: (id: string | undefined) => void = () => undefined;
let clock = 0;
const closedTabs: string[] = [];

let turn = 0; // the last document asked for wins
/** Editors no longer shown that still save their last edits, by document. */
export const closing = new Map<string, Promise<void>>();

export const currentId = () => active?.id;

const iconHTML = (icon: string) => icon ? unicode2Emoji(icon, "tab-icon", true) : '<svg class="tab-icon"><use xlink:href="#iconFile"></use></svg>';

const paintHead = (tab: Tab) => {
    tab.head.innerHTML = `${iconHTML(tab.icon)}<span class="tab-text">${escapeHtml(tab.title)}</span><svg class="tab-close" data-close><use xlink:href="#iconClose"></use></svg>`;
    tab.head.title = tab.title;
};

const release = (tab: Tab, deleted = false) => {
    const {editor, panel, id} = tab;
    if (!editor) {
        return;
    }
    tab.editor = tab.refresh = undefined;
    if (deleted) {
        editor.destroy();
        panel.remove();
        return;
    }
    saveScroll(editor.protyle);
    panel.classList.add("fn__none");
    const end = () => {
        editor.destroy();
        panel.remove();
        if (closing.get(id) === done) {
            closing.delete(id);
        }
    };
    const done: Promise<void> = editor.flushPendingTransactions().then(end, end);
    closing.set(id, done);
};

const remember = () => {
    localStorage.setItem("tabs", JSON.stringify({open: tabs.map(({id, title, icon, notebook}) => ({id, title, icon, notebook})), active: active?.id}));
};

const select = (tab: Tab) => {
    if (active && active !== tab) {
        active.head.classList.remove("tab--active");
        active.panel.classList.add("fn__none");
        if (active.editor) {
            saveScroll(active.editor.protyle);
        }
    }
    active = tab;
    turn++;
    tab.used = ++clock;
    tab.head.classList.add("tab--active");
    tab.head.scrollIntoView({block: "nearest", inline: "nearest"});
    tab.panel.classList.remove("fn__none");
    document.title = `${tab.title} - Happy Note`;
    const live = tabs.filter(item => item.editor && item !== tab).sort((a, b) => a.used - b.used);
    live.slice(0, Math.max(0, live.length - LIVE + 1)).forEach(release);
    remember();
    changed(tab.id);
};

const createEditor = (tab: Tab, request: OpenRequest) => {
    tab.panel = document.createElement("div");
    tab.panel.className = "doc-panel fn__flex-1";
    panels.append(tab.panel);
    const root = request.id === tab.id;
    tab.editor = new Protyle(state.app, tab.panel, {
        action: (request.zoomIn ? [Constants.CB_GET_FOCUS, Constants.CB_GET_ALL] :
            request.action?.length ? request.action : [Constants.CB_GET_FOCUS, root ? Constants.CB_GET_SCROLL : Constants.CB_GET_CONTEXT]) as any,
        blockId: request.id,
        rootId: tab.id,
        notebookId: tab.notebook,
        render: {title: true, background: true, scroll: true},
        typewriterMode: true,
        after: (editor: Protyle) => {
            request.after?.(editor.protyle);
            state.refreshSide();
        },
    });
    const editor = tab.editor;
    editor.protyle.element.tabIndex = -1;
    const refresh = createPushedDocumentReload(editor.protyle, () => editor.flushPendingTransactions(), () => tab.editor !== editor);
    tab.refresh = () => refresh(tab.id);
};

// Shows a block in an editor that already has its document open.
const reveal = (editor: Protyle, request: OpenRequest, root: string) => {
    const protyle = editor.protyle;
    if (request.zoomIn) {
        zoomOut({protyle, id: request.id});
        return;
    }
    const element = Array.from(protyle.wysiwyg.element.querySelectorAll<HTMLElement>(`[data-node-id="${request.id}"]`))
        .find(item => item.clientHeight > 0 && !item.parentElement.closest('[data-type="NodeBlockQueryEmbed"]'));
    if (request.id === root) {
        if (protyle.block.showAll) {
            zoomOut({protyle, id: root});
        }
        return;
    }
    if (element) {
        const range = focusBlock(element);
        if (range) {
            protyle.toolbar.range = range;
        }
        scrollCenter(protyle, element, "center");
        highlightById(protyle, request.id, "center");
        return;
    }
    fetchPost("/api/filetree/getDoc", {id: request.id, mode: 3, size: window.siyuan.config.editor.dynamicLoadBlocks}, (data: any) => {
        onGet({data, protyle, action: [Constants.CB_GET_HL, Constants.CB_GET_FOCUS, Constants.CB_GET_CONTEXT] as any});
    });
};

const addTab = (info: Pick<Tab, "id" | "title" | "icon" | "notebook">, at: number) => {
    const tab: Tab = {...info, used: 0, head: document.createElement("div"), panel: document.createElement("div")};
    tab.head.className = "tab";
    tab.head.draggable = true;
    tab.head.dataset.id = tab.id;
    paintHead(tab);
    tabs.splice(at, 0, tab);
    bar.insertBefore(tab.head, bar.children[at] || null);
    return tab;
};

const describe = (tab: Tab, title: string, icon: string) => {
    if (tab.title === title && tab.icon === icon) {
        return;
    }
    Object.assign(tab, {title, icon});
    paintHead(tab);
    if (tab === active) {
        document.title = `${title} - Happy Note`;
    }
    remember();
};

export const open = async (request: OpenRequest) => {
    let info: any;
    const mine = request.background ? 0 : ++turn;
    const stale = () => mine && mine !== turn;
    // A whole document that the caller or an open tab describes needs no question to the server.
    const known = request.doc || tabs.find(item => item.id === request.id);
    if (known) {
        info = {rootID: request.id, rootTitle: known.title, rootIcon: known.icon, box: known.notebook};
    } else {
        try {
            info = await api("block/getBlockInfo", {id: request.id});
        } catch (error) {
            showMessage((error as Error).message, 5000, "error");
            if ((error as any).code) {
                close(request.id);
            }
            return;
        }
        if (stale()) {
            return;
        }
    }
    let tab = tabs.find(item => item.id === info.rootID);
    if (!tab) {
        tab = addTab({id: info.rootID, title: info.rootTitle, icon: info.rootIcon, notebook: info.box},
            active ? tabs.indexOf(active) + 1 : tabs.length);
        if (tabs.length > MOST) {
            close(tabs.filter(item => item !== tab && item !== active).sort((a, b) => a.used - b.used)[0].id);
        }
        if (request.background) {
            remember();
            return;
        }
    } else {
        describe(tab, info.rootTitle, info.rootIcon);
        if (request.background) {
            return;
        }
    }
    if (!tab.editor && closing.has(tab.id)) {
        await closing.get(tab.id);
        if (stale() || !tabs.includes(tab)) {
            return;
        }
    }
    if (tab.editor) {
        select(tab);
        reveal(tab.editor, request, tab.id);
    } else {
        createEditor(tab, request);
        select(tab);
    }
};

const activate = (tab: Tab) => {
    if (tab.editor) {
        select(tab);
    } else {
        void open({id: tab.id});
    }
};

export const close = (id = active?.id, deleted = false) => {
    const at = tabs.findIndex(tab => tab.id === id);
    if (at < 0) {
        return;
    }
    const [tab] = tabs.splice(at, 1);
    release(tab, deleted);
    tab.head.remove();
    closedTabs.push(tab.id);
    if (active === tab) {
        active = undefined;
        const next = tabs[Math.min(at, tabs.length - 1)];
        if (next) {
            activate(next);
        } else {
            document.title = "Happy Note";
            changed(undefined);
        }
    }
    remember();
};

export const closeOthers = (id: string) => tabs.map(tab => tab.id).filter(item => item !== id).forEach(item => close(item));

export const reopen = () => {
    const id = closedTabs.pop();
    if (id) {
        void open({id});
    }
};

export const step = (by: number) => {
    if (active && tabs.length > 1) {
        activate(tabs[(tabs.indexOf(active) + by + tabs.length) % tabs.length]);
    }
};

export const goTo = (index: number) => {
    const tab = index === 9 ? tabs.at(-1) : tabs[index - 1];
    if (tab) {
        activate(tab);
    }
};

export const renamed = (id: string, title: string) => {
    const tab = tabs.find(item => item.id === id);
    if (tab) {
        describe(tab, title, tab.icon);
    }
};

export const iconChanged = (id: string, icon: string) => {
    const tab = tabs.find(item => item.id === id);
    if (tab) {
        describe(tab, tab.title, icon);
    }
};

/** Loads documents again after the connection was lost or files were synced. */
export const reloadAll = (ids?: string[]) => {
    tabs.filter(tab => tab.editor && (!ids || ids.includes(tab.id))).forEach(tab => {
        if (tab === active) {
            tab.refresh();
        } else {
            release(tab);
        }
    });
    tabs.filter(tab => !ids || ids.includes(tab.id)).forEach(tab =>
        api("block/getBlockInfo", {id: tab.id}).then(info => describe(tab, info.rootTitle, info.rootIcon), () => undefined));
};

export const removed = (ids: string[]) => ids.forEach(id => {
    close(id, true);
    const at = closedTabs.indexOf(id);
    if (at > -1) {
        closedTabs.splice(at, 1);
    }
});

export const initTabs = (tabBar: HTMLElement, host: HTMLElement, onChange: (id: string | undefined) => void) => {
    bar = tabBar;
    panels = host;
    changed = onChange;
    state.editors = () => tabs.filter(tab => tab.editor).map(tab => tab.editor);
    state.current = () => active?.editor;
    state.open = open;
    const tabAt = (event: Event) => {
        const head = (event.target as HTMLElement).closest<HTMLElement>(".tab");
        return tabs.find(tab => tab.head === head);
    };
    bar.addEventListener("click", event => {
        const tab = tabAt(event);
        if (tab && (event.target as HTMLElement).closest("[data-close]")) {
            close(tab.id);
        } else if (tab) {
            activate(tab);
        }
    });
    bar.addEventListener("auxclick", event => {
        const tab = tabAt(event);
        if (tab && event.button === 1) {
            event.preventDefault();
            close(tab.id);
        }
    });
    bar.addEventListener("wheel", event => {
        bar.scrollLeft += event.deltaY || event.deltaX;
    }, {passive: true});
    let dragged: Tab | undefined;
    bar.addEventListener("dragstart", event => {
        dragged = tabAt(event);
        event.dataTransfer.effectAllowed = "move";
    });
    bar.addEventListener("dragover", event => {
        const over = tabAt(event);
        if (dragged && over && over !== dragged) {
            event.preventDefault();
            const rect = over.head.getBoundingClientRect();
            const after = event.clientX > rect.left + rect.width / 2;
            tabs.splice(tabs.indexOf(dragged), 1);
            tabs.splice(tabs.indexOf(over) + (after ? 1 : 0), 0, dragged);
            over.head[after ? "after" : "before"](dragged.head);
        }
    });
    bar.addEventListener("dragend", () => {
        dragged = undefined;
        remember();
    });
    window.addEventListener("beforeunload", () => {
        if (active?.editor) {
            saveScroll(active.editor.protyle);
        }
    });
};

/** Shows the tabs that were open last time. Only the active one is loaded. */
export const restore = async () => {
    const saved = JSON.parse(localStorage.getItem("tabs") || "{}");
    const list: Tab[] = (saved.open || []).filter((item: Tab) => item.id && item.title).slice(-MOST);
    list.forEach(item => addTab(item, tabs.length));
    if (saved.active) {
        await open({id: saved.active});
    }
};

// dropMissing closes tabs left from documents deleted meanwhile, or from
// another notes folder at the same address.
export const dropMissing = async () => {
    if (tabs.length) {
        const there = await api("block/checkBlocksExist", {ids: tabs.map(tab => tab.id)});
        removed(Object.keys(there).filter(id => !there[id]));
    }
};
