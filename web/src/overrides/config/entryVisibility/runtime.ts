// Which menu entries exist. SiYuan lets users choose; here the list is fixed:
// entries for features this app does not have are hidden.
import {getEntryCatalogChildren} from "./catalog";
import {resolveEntryOrder} from "./order";

const hidden = [
    /flashcard/i, /\bai\b/i, /\.ai[A-Z]/, /\bav\b/i, /database/i, /template/i, /widget/i, /plugin/i, /agent/i, /ocr/i, /cloud/i, /record/i, /mindmap/i,
    /removeCard|copyAsPNG|copyWebURL|transferBlockRef|optimizeTypography|netImg2LocalAsset|netAssets2LocalAssets|uploadAssets2CDN|shareWithLiandi/,
    /attributeView/i, /openBy|newWindow|showInFolder/, /wechat|reminder|insertHTMLFile/i, /cardDeck|quickMakeCard/i, /newFileAtPath/, /export/i,
];

// Menu items named by their ID alone.
const hiddenItems = new Set([
    "riffCard", "graphView", "fileHistory", "outline", "backlinks", "search", "headingNumber", "insertHTMLFile", "addToAgent", "setBlockReminder",
    "reminder", "wechatReminder", "rename", "renameAsset", "openBy", "showInFolder", "editByAI",
]);

export const isEntryVisible = (path: string) => !hidden.some(item => item.test(path));
export const getConfiguredEntryVisibility = (path: string, _stopAt?: string) => isEntryVisible(path);

export const getEntryOrder = (parent: string) => {
    const nodes: any[] = getEntryCatalogChildren(parent) || [];
    return resolveEntryOrder(nodes.map(item => item.key), undefined,
        new Set(nodes.filter(item => item.type === "separator").map(item => item.key)));
};

const tidy = (items: HTMLElement[]) => {
    // No separator first, last, or after another one.
    let last: HTMLElement | undefined;
    items.forEach(item => {
        if (item.classList.contains("fn__none")) {
            return;
        }
        if (item.classList.contains("b3-menu__separator") && (!last || last.classList.contains("b3-menu__separator"))) {
            item.classList.add("fn__none");
            return;
        }
        last = item;
    });
    if (last?.classList.contains("b3-menu__separator")) {
        last.classList.add("fn__none");
    }
};

export const applyMenuEntryVisibility = (menu: HTMLElement) => {
    menu.querySelectorAll<HTMLElement>(".b3-menu__item[data-id]").forEach(item => {
        if (hiddenItems.has(item.dataset.id) || !isEntryVisible(item.dataset.id)) {
            item.classList.add("fn__none");
        }
    });
    menu.querySelectorAll<HTMLElement>(".b3-menu__items").forEach(list => tidy(Array.from(list.children) as HTMLElement[]));
};

export const applyToolbarEntryVisibility = (_element: HTMLElement) => undefined as void;
export const applyBreadcrumbEntryVisibility = (_element: HTMLElement) => undefined as void;
export const applyDockEntryVisibility = () => undefined as void;
export const getActiveEntryProfile = () => undefined as any;
