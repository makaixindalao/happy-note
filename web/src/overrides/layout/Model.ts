// Connection to the kernel. Replaces SiYuan's version, which also drives its
// plugins, settings sync and layout.
import {Constants} from "../constants";
import {state} from "shell/state";

interface Options {
    id: string;
    type?: string;
    callback?: () => void;
    msgCallback?: (data: any) => void;
}

export class Model {
    public ws: WebSocket;
    public reqId: number;
    public parent: any;
    public app: any;
    private closed = false;
    private timer = 0;
    private opened = false;

    constructor(options: {app: any}) {
        this.app = options.app;
    }

    public connect(options: Options) {
        if (this.closed) {
            return;
        }
        const scheme = location.protocol === "https:" ? "wss" : "ws";
        const ws = new WebSocket(`${scheme}://${location.host}/ws?app=${Constants.SIYUAN_APPID}&id=${options.id}&type=${options.type || ""}`);
        this.ws = ws;
        const main = options.type === "main";
        ws.onopen = () => {
            if (main) {
                state.onConnection(true);
            }
            options.callback?.();
            if (this.opened && main) {
                state.onReconnect();
            }
            this.opened = true;
        };
        ws.onmessage = event => options.msgCallback?.call(this, JSON.parse(event.data));
        ws.onclose = () => {
            if (!this.closed) {
                if (main) {
                    state.onConnection(false);
                }
                this.timer = window.setTimeout(() => this.connect(options), 2000);
            }
        };
    }

    public send(_cmd: string, _param: unknown) {
        // The kernel does not listen for commands here.
    }

    public dispose() {
        this.closed = true;
        clearTimeout(this.timer);
        this.ws?.close();
    }

    public disconnect() {
        this.dispose();
    }
}
