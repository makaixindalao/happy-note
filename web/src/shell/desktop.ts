// What the app's own window and the page tell each other.
import {allSaved} from "./connection";
import {state} from "./state";
import {closing} from "./tabs";

const host = (window as any).chrome?.webview as {postMessage: (message: string) => void} | undefined;
const tell = (message: object) => host?.postMessage(JSON.stringify(message));

/** Whether this is the app's window rather than a browser. */
export const inWindow = !!host;

export const tellTheme = (dark: boolean) => tell({dark});

/** Waits until everything typed so far is saved. */
const saved = async () => {
    await Promise.all([...state.editors().map(editor => editor.flushPendingTransactions()), ...closing.values()]);
    await allSaved();
};

const links = () => {
    window.open = url => {
        tell({link: new URL(String(url), location.href).href});
        return null;
    };
    const follow = (event: MouseEvent) => {
        const link = (event.target as HTMLElement).closest?.("a[href]") as HTMLAnchorElement;
        if (link && !event.defaultPrevented && /^(https?|mailto|tel):/.test(link.href) && (link.origin !== location.origin || link.target === "_blank")) {
            event.preventDefault();
            tell({link: link.href});
        }
    };
    window.addEventListener("click", follow);
    window.addEventListener("auxclick", follow);
};

export const initDesktop = () => {
    // A file dropped beside the text would replace the app.
    ["dragover", "drop"].forEach(name => window.addEventListener(name, (event: DragEvent) => {
        if (!event.defaultPrevented && event.dataTransfer?.types.includes("Files")) {
            event.preventDefault();
            event.dataTransfer.dropEffect = "none";
        }
    }));
    if (!host) {
        return;
    }
    (window as any).happyClose = () => saved().finally(() => tell({saved: true}));
    links();
    // The browser's own menu only makes sense where text can be edited or copied.
    window.addEventListener("contextmenu", event => {
        const field = (event.target as HTMLElement).closest?.("input, textarea, [contenteditable='true']");
        if (!field && getSelection().isCollapsed) {
            event.preventDefault();
        }
    });
    const title = document.querySelector("title");
    tell({title: document.title});
    new MutationObserver(() => tell({title: document.title})).observe(title, {childList: true});
};
