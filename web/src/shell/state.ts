// What the editor overrides and the shell share.
import type {Protyle} from "siyuan/protyle";

export interface OpenRequest {
    id: string;
    action?: string[];
    zoomIn?: boolean;
    background?: boolean;
    after?: (protyle: any) => void;
    /** Set when the request is for a whole document that the caller already
     * knows: its tab then opens without asking the server first. */
    doc?: {title: string, icon: string, notebook: string};
}

export const state = {
    /** SiYuan's editor expects an app object; there are no plugins here. */
    app: {plugins: [] as any[], appId: ""} as any,
    /** Every live editor in a tab. */
    editors: () => [] as Protyle[],
    current: () => undefined as Protyle | undefined,
    open: async (_request: OpenRequest): Promise<void> => undefined,
    /** Called when the editor wants the outline or backlinks refreshed. */
    refreshSide: () => undefined as void,
    /** Main connection messages. */
    onEvent: (_event: any) => undefined as void,
    /** The main connection opened or closed. */
    onConnection: (_up: boolean) => undefined as void,
    /** The connection came back after being lost. */
    onReconnect: () => undefined as void,
};

export const api = async <T = any>(path: string, body: object = {}): Promise<T> => {
    const response = await fetch("/api/" + path, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify(body),
    }).catch(error => {
        throw error instanceof TypeError ? new Error("连不上笔记服务，请稍后再试") : error;
    });
    if (!response.ok) {
        throw new Error(`${path}: HTTP ${response.status}`);
    }
    const out = await response.json();
    if (out.code !== 0) {
        throw Object.assign(new Error(out.msg || path), {code: out.code});
    }
    return out.data;
};
