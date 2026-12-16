// Opening documents and attachments, handed to the shell's tabs.
import {state} from "shell/state";

export const openFileById = async (options: any) => {
    await state.open({
        id: options.id,
        action: options.action,
        zoomIn: options.zoomIn,
        background: options.keepCursor,
        after: options.afterOpen,
    });
};

export const openFile = async (options: any) => {
    if (options.assetPath) {
        openAsset(options.app, options.assetPath, options.page);
        return;
    }
    await openFileById(options);
};

// Attachments open in the browser, which can show images, PDF, audio and video.
export const openAsset = (_app: any, path: string, page?: number | string, _position?: string) => {
    window.open("/" + path.replace(/^\//, "") + (typeof page === "number" ? `#page=${page}` : ""), "_blank", "noopener");
};

export const openAssetInBackground = openAsset;

export const openBy = (url: string, _type: "folder" | "app") => openAsset(undefined, url);

export const newTab = () => undefined as any;
export const isCurrentEditor = (id: string) => state.current()?.protyle.block.rootID === id;
export const invalidateOutlineRequest = () => undefined as void;
export const updatePanelByEditor = () => state.refreshSide();
export const updateOutline = () => state.refreshSide();
export const updateBacklinkGraph = () => state.refreshSide();
