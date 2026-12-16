// SiYuan's layout tree does not exist here; editors live in the shell's tabs.
import {state} from "shell/state";

export const getAllEditor = () => {
    const editors: any[] = [...state.editors()];
    window.siyuan.dialogs.forEach((item: any) => {
        Object.values(item.editors || {}).forEach(editor => editors.push(editor));
    });
    window.siyuan.blockPanels.forEach((item: any) => editors.push(...item.editors));
    return editors;
};

export const getAllModels = () => ({
    editor: [] as any[], graph: [] as any[], asset: [] as any[], outline: [] as any[], backlink: [] as any[], search: [] as any[],
    inbox: [] as any[], files: [] as any[], bookmark: [] as any[], tag: [] as any[], custom: [] as any[],
});

export const getAllWnds = () => undefined as void;
export const getAllTabs = () => [] as any[];
export const getAllDocks = () => [] as any[];
