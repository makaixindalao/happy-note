import {Constants} from "siyuan/constants";
import {reloadEmoji} from "siyuan/emoji";
import {Menus} from "siyuan/menus";
import {Model} from "siyuan/layout/Model";
import {ensureLute} from "siyuan/protyle/util/lute";
import {initMessage, showMessage} from "siyuan/dialog/message";
import {initTooltips} from "siyuan/dialog/tooltip";
import {initBlockPopover} from "siyuan/block/popover";
import {windowMouseMove} from "siyuan/boot/globalEvent/mousemove";
import {globalClick} from "siyuan/boot/globalEvent/click";
import {dragOverScroll, stopScrollAnimation} from "siyuan/boot/globalEvent/dragover";
import {matchHotKey} from "siyuan/protyle/util/hotKey";
import {applyPlatformClasses} from "siyuan/protyle/util/compatibility";
import {goBack, goForward} from "siyuan/util/backForward";
import {hideTooltip} from "siyuan/dialog/tooltip";
import {genUUID} from "siyuan/util/genID";
import {initHoverInput} from "siyuan/util/hoverInput";
import {api, state} from "./shell/state";
import {buildConfig, initStorage, saveSettings, settings} from "./shell/config";
import * as tabs from "./shell/tabs";
import {focusDoc, initTree, locate, newDoc, newNotebook, refreshTree} from "./shell/tree";
import {initSide, refreshSide} from "./shell/side";
import {openSearch} from "./shell/search";
import {applyAppearance, openSettings} from "./shell/settings";
import {initSync, onStatus, syncNow} from "./shell/sync";
import {initConnection} from "./shell/connection";
import {initDesktop} from "./shell/desktop";

const $ = (id: string) => document.getElementById(id);

const prepare = async () => {
    const [languages, storage] = await Promise.all([
        fetch("/appearance/langs/zh-CN.json").then(r => r.json()),
        api("storage/getLocalStorage"),
        ensureLute(),
    ]);
    state.app.appId = Constants.SIYUAN_APPID;
    (window as any).siyuan = {
        zIndex: 10, reqIds: {}, notebooks: [],
        emojis: [{id: "custom", title: "Custom", title_zh_cn: "自定义", title_ja_jp: "", items: []}], // the rest follows after the start
        backStack: [], dialogs: [], blockPanels: [], menus: {}, layout: {}, closedTabs: [],
        ws: undefined, languages, storage: initStorage(storage), isReady: true, isPublish: false,
        ctrlIsPressed: false, shiftIsPressed: false, altIsPressed: false,
    };
    window.siyuan.config = buildConfig("zh-CN", storage["happy-note-keymap"]);
    applyPlatformClasses();
    window.siyuan.menus = new Menus(state.app);
    initMessage();
    await applyAppearance();
};

const connect = () => {
    const model = new Model({app: state.app});
    window.siyuan.ws = model as any;
    model.connect({
        id: genUUID(), type: "main", msgCallback: (event: any) => {
            switch (event.cmd) {
                case "reloadTree":
                    void refreshTree();
                    break;
                case "rename":
                    tabs.renamed(event.data.id, event.data.title);
                    break;
                case "removeDoc":
                    tabs.removed(event.data.ids);
                    break;
                case "syncStatus":
                    onStatus(event.data);
                    break;
                case "reloadDocs":
                    tabs.reloadAll(event.data.ids);
                    void refreshTree();
                    break;
                case "transactions": {
                    event.data.forEach((t: any) => t.doOperations?.forEach((op: any) => {
                        if (op.action === "updateAttrs" && op.data?.new) {
                            tabs.iconChanged(op.id, op.data.new.icon || "");
                        }
                    }));
                    if (event.context.rootIDs.includes(tabs.currentId())) {
                        refreshSide();
                    }
                    break;
                }
            }
        },
    });
    state.onReconnect = () => {
        tabs.reloadAll();
        void refreshTree();
    };
};

const shortcuts = () => {
    const keys = window.siyuan.config.keymap.general as any;
    const actions: [string, () => void][] = [
        ["globalSearch", () => openSearch()], ["recentDocs", () => openSearch()], ["search", () => openSearch(true)],
        ["newFile", () => void newDoc()], ["closeTab", () => tabs.close()], ["recentClosed", tabs.reopen], ["config", openSettings], ["syncNow", () => void syncNow()],
        ["goToTabNext", () => tabs.step(1)], ["goToTabPrev", () => tabs.step(-1)],
        ["goToEditTabNext", () => tabs.step(1)], ["goToEditTabPrev", () => tabs.step(-1)],
        ["goBack", () => void goBack(state.app)], ["goForward", () => void goForward(state.app)],
        ["editReadonly", () => {
            saveSettings({readOnly: !settings.readOnly});
            location.reload();
        }],
        ...Array.from({length: 9}, (_, i): [string, () => void] => [`goToTab${i + 1}`, () => tabs.goTo(i + 1)]),
    ];
    const pressed = (event: KeyboardEvent) => {
        window.siyuan.ctrlIsPressed = event.ctrlKey || event.metaKey;
        window.siyuan.shiftIsPressed = event.shiftKey;
        window.siyuan.altIsPressed = event.altKey;
        document.body.classList.toggle("body--shift-pressed", event.shiftKey);
    };
    window.addEventListener("keydown", event => {
        pressed(event);
        if (event.defaultPrevented || event.isComposing) {
            return;
        }
        if (event.key === "Escape" && !event.repeat) {
            const dialog = window.siyuan.dialogs.at(-1);
            if (!window.siyuan.menus.menu.element.classList.contains("fn__none")) {
                window.siyuan.menus.menu.remove();
            } else if (dialog) {
                dialog.destroy();
            }
            return;
        }
        if (!window.siyuan.menus.menu.element.classList.contains("fn__none") && (window.siyuan.menus.menu as any).handleKeydown?.(event)) {
            event.preventDefault();
            return;
        }
        const found = actions.find(([name]) => keys[name] && matchHotKey(keys[name], event));
        if (found) {
            event.preventDefault();
            found[1]();
        }
    });
    window.addEventListener("keyup", pressed);
    window.addEventListener("blur", () => {
        window.siyuan.ctrlIsPressed = window.siyuan.shiftIsPressed = window.siyuan.altIsPressed = false;
        document.body.classList.remove("body--shift-pressed");
    });
};

// What the editor needs from the page around it: gutter, table handles,
// closing menus and scrolling while dragging.
const pageEvents = () => {
    initHoverInput();
    initTooltips();
    initBlockPopover(state.app);
    window.addEventListener("mousemove", event => windowMouseMove(event));
    window.addEventListener("click", event => globalClick(event as any));
    document.body.addEventListener("pointerleave", () => {
        document.querySelectorAll(".protyle-gutters").forEach(item => {
            item.classList.add("fn__none");
            item.innerHTML = "";
        });
        hideTooltip();
    });
    window.addEventListener("dragover", event => {
        const editor = (event.target as HTMLElement).closest?.(".protyle")?.querySelector(".protyle-content") as HTMLElement;
        if (editor) {
            dragOverScroll(event, editor.getBoundingClientRect(), editor);
        } else {
            stopScrollAnimation();
        }
    });
    ["dragend", "drop"].forEach(name => window.addEventListener(name, () => stopScrollAnimation()));
    matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
        if (settings.theme === "system") {
            void applyAppearance();
        }
    });
};

const chrome = () => {
    const side = $("side");
    side.style.width = settings.sideWidth + "px";
    $("split").addEventListener("pointerdown", down => {
        down.preventDefault();
        const from = side.offsetWidth - down.clientX;
        const move = (event: PointerEvent) => side.style.width = Math.min(560, Math.max(160, from + event.clientX)) + "px";
        window.addEventListener("pointermove", move);
        window.addEventListener("pointerup", () => {
            window.removeEventListener("pointermove", move);
            saveSettings({sideWidth: side.offsetWidth});
        }, {once: true});
    });
    const info = $("info");
    info.classList.toggle("fn__none", !settings.showInfo);
    $("b-info").addEventListener("click", () => {
        saveSettings({showInfo: !settings.showInfo});
        info.classList.toggle("fn__none", !settings.showInfo);
        refreshSide();
    });
    $("b-search").addEventListener("click", () => openSearch());
    $("b-new").addEventListener("click", () => void newDoc());
    $("b-box").addEventListener("click", () => void newNotebook());
    $("b-locate").addEventListener("click", () => {
        const protyle = state.current()?.protyle;
        if (protyle) {
            void locate(protyle.block.rootID, {notebook: protyle.notebookId, path: protyle.path});
        }
    });
    $("b-settings").addEventListener("click", openSettings);
};

const start = async () => {
    initConnection();
    initDesktop();
    await prepare();
    chrome();
    pageEvents();
    shortcuts();
    initSide($("outline"), $("backlinks"));
    tabs.initTabs($("tabs"), $("docs"), id => {
        $("empty").classList.toggle("fn__none", !!id);
        void focusDoc(id);
        refreshSide();
    });
    void initSync($("b-sync"), openSettings);
    connect();
    const tree = initTree($("tree"));
    await tabs.restore();
    await tree;
    performance.mark("happy-ready");
    reloadEmoji();
    void tabs.dropMissing();
    (window as any).happyNote = {open: state.open, editors: state.editors, current: state.current};
};

start().catch(error => {
    console.error(error);
    const message = "启动失败：" + error.message;
    if (window.siyuan?.languages) {
        showMessage(message, 0, "error");
    } else {
        document.body.textContent = message;
    }
});
