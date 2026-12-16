// Keeps edits safe while the server cannot be reached. A save is held and sent
// again until it is answered. It carries a number, so that the server carries it
// out once, even when only the answer got lost.
import {genUUID} from "siyuan/util/genID";
import {state} from "./state";

const PAUSE = 3000; // between attempts
const PATIENCE = 30000; // for one attempt
const BEACON = 60000; // the most a page may still send while it closes

let saving = 0;
let held = 0; // saves waiting for the connection
let loggedOut = false;
let connected = true;
let leaving = false;
let unloading = false;
let wakers: (() => void)[] = [];
let late = 0;

const isSave = (url: string, method?: string) =>
    method === "POST" && /^\/api\/(transactions|filetree\/renameDoc|attr\/setBlockAttrs)$/.test(new URL(url, location.href).pathname);

const notice = () => {
    let bar = document.getElementById("offline");
    if (connected && !held) {
        bar?.remove();
        return;
    }
    if (!bar) {
        bar = document.createElement("div");
        bar.id = "offline";
        document.body.append(bar);
    }
    const text = loggedOut ? '登录已过期。请<a href="/" target="_blank">在新标签页登录</a>，这里还没保存的内容会随后自动保存。' :
        "连接已断开，正在重连。现在写的内容会在连上后自动保存，请先不要关闭页面。";
    if (bar.innerHTML !== text) {
        bar.innerHTML = text;
    }
};

const wake = () => {
    wakers.forEach(go => go());
    wakers = [];
};

const pause = () => new Promise<void>(resolve => {
    wakers.push(resolve);
    setTimeout(resolve, PAUSE);
});

const save = async (send: typeof fetch, input: RequestInfo | URL, init: RequestInit) => {
    const headers = new Headers(init.headers);
    headers.set("X-Save", genUUID());
    let waits = false;
    saving++;
    try {
        for (; ;) {
            const attempt = new AbortController();
            const stop = () => attempt.abort();
            const timer = setTimeout(stop, PATIENCE);
            init.signal?.addEventListener("abort", stop);
            try {
                const response = await send(input, {...init, headers, signal: attempt.signal,
                    keepalive: unloading && typeof init.body === "string" && init.body.length * 3 < BEACON});
                if (response.status !== 401 && (response.status < 502 || response.status > 504)) {
                    return response;
                }
                loggedOut = response.status === 401;
            } catch (error) {
                if (init.signal?.aborted) {
                    throw error;
                }
            } finally {
                clearTimeout(timer);
                init.signal?.removeEventListener("abort", stop);
            }
            if (!waits) {
                waits = true;
                held++;
            }
            notice();
            await pause();
        }
    } finally {
        saving--;
        if (waits) {
            held--;
            loggedOut = loggedOut && held > 0;
            notice();
        }
    }
};

/** Waits until everything sent so far is saved. */
export const allSaved = async () => {
    while (saving) {
        await new Promise(resolve => setTimeout(resolve, 20));
    }
};

export const initConnection = () => {
    const send = window.fetch.bind(window);
    window.fetch = async (input, init) => {
        if (isSave(input instanceof Request ? input.url : String(input), init?.method)) {
            return save(send, input, init);
        }
        const response = await send(input, init);
        if (response.status === 401) { // the login has ended
            if (saving) {
                throw new Error("登录已过期");
            }
            if (!leaving) {
                leaving = true;
                location.reload();
            }
        }
        return response;
    };
    state.onConnection = up => {
        clearTimeout(late);
        if (up) {
            connected = true;
            notice();
            wake();
        } else if (connected) {
            late = window.setTimeout(() => {
                connected = false;
                notice();
            }, 1500);
        }
    };
    window.addEventListener("online", wake);
    window.addEventListener("beforeunload", event => {
        unloading = true;
        setTimeout(() => unloading = false, 1000); // the page may stay after all
        state.editors().forEach(editor => void editor.flushPendingTransactions());
        if (saving && !leaving) {
            event.preventDefault();
        }
    });
};
