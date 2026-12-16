import {confirmDialog} from "siyuan/dialog/confirmDialog";
import {showMessage} from "siyuan/dialog/message";
import {escapeHtml, escapeHtmlTextAndAttr} from "siyuan/util/escape";
import {api} from "./state";

interface Status {
    state: "off" | "idle" | "running" | "ok" | "error" | "confirm" | "host";
    msg: string;
    time: number;
    hostKey?: string;
    remote?: {device: string, time: number, files: number, size: number};
    copies?: string[];
}

let button: HTMLElement;
let status: Status = {state: "off", msg: "", time: 0};
let configure: () => void;

const when = (time: number) => new Date(time).toLocaleString("zh-CN", {month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit"});

const showStatus = (next: Status) => {
    status = next;
    const icon = {off: "iconCloudOff", error: "iconCloudError", confirm: "iconCloudError", host: "iconCloudError", running: "iconRefresh"} as Record<string, string>;
    button.innerHTML = `<svg${status.state === "running" ? ' class="fn__rotate"' : ""}><use xlink:href="#${icon[status.state] || "iconCloudSucc"}"></use></svg>`;
    button.classList.toggle("side-bar__warn", icon[status.state] === "iconCloudError");
    const text = status.state === "off" ? "同步还没有设置" : status.msg || "同步";
    button.title = `${text}${status.time ? `\n上次同步：${when(status.time)}` : ""}\n点击立即同步 (F9)`;
    document.querySelectorAll(".sync-status").forEach(item => item.textContent = status.state === "off" ? "" : text);
};

/** Any sync may end with conflict copies, also one nobody asked for. */
export const onStatus = (next: Status) => {
    showStatus(next);
    if (next.copies?.length) {
        showMessage(escapeHtml(next.msg) + "：<br>" + next.copies.map(escapeHtml).join("<br>"), 0);
    }
};

const ask = (title: string, text: string, yes: () => void) => confirmDialog({title, text, confirm: yes} as any);

/** Syncs now, and passes on the questions a first sync raises. */
export const syncNow = async (answer: {merge?: boolean, hostKey?: string} = {}): Promise<void> => {
    if (status.state === "off") {
        configure();
        return;
    }
    const result = await api<Status>("sync/run", answer).catch(error => ({state: "error", msg: error.message, time: 0} as Status));
    if (result.state === "host") {
        ask("确认服务器", `第一次连接这台服务器。它的指纹是：<br><br><code class="fn__code">${escapeHtml(result.hostKey)}</code><br><br>
在服务器上运行 <code class="fn__code">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code>（按上面的密钥类型换文件名）可以核对。确认是你的服务器吗？`,
        () => void syncNow({...answer, hostKey: result.hostKey}));
    } else if (result.state === "confirm") {
        const r = result.remote;
        ask("这个位置已经有同步数据", `来自设备“${escapeHtml(r.device || "未知")}”，${when(r.time)}，共 ${r.files} 个文件。<br><br>
继续会把两边的笔记合并到一起，之后两边内容相同；同一篇文档内容不同时，两份都会保留。<br><br>如果这是思源正在使用的存储位置，请取消，换一个单独的存储桶或文件夹。`,
        () => void syncNow({...answer, merge: true}));
    } else if (result.state === "error") {
        showMessage("同步失败：" + escapeHtml(result.msg), 8000, "error");
    } else if (!result.copies?.length) { // onStatus tells about copies
        showMessage(escapeHtml(result.msg), 3000);
    }
};

const fields: Record<string, [string, string, string, string?][]> = {
    s3: [
        ["s3.endpoint", "服务地址", "https://s3.example.com"], ["s3.region", "地域", "us-east-1"],
        ["s3.bucket", "存储桶", "单独给笔记用的桶"], ["s3.accessKey", "Access Key", ""],
        ["s3.secretKey", "Secret Key", "", "s3"], ["s3.pathStyle", "路径方式访问", "MinIO 等自建服务一般要打开"],
    ],
    webdav: [
        ["webdav.url", "服务地址", "https://example.com/dav"], ["webdav.user", "用户名", ""],
        ["webdav.password", "密码", "", "webdav"], ["webdav.dir", "文件夹", "happy-note"],
    ],
    sftp: [
        ["sftp.host", "服务器", "IP 或域名"], ["sftp.port", "端口", "22"], ["sftp.user", "用户名", ""],
        ["sftp.password", "密码", "用密钥登录时留空", "sftp"],
        ["sftp.keyFile", "密钥文件", "留空时使用 ~/.ssh 里的密钥"], ["sftp.keyPassword", "密钥密码", "密钥没有密码时留空", "sftpKey"],
        ["sftp.dir", "文件夹", "happy-note（在用户主目录下）"],
    ],
    server: [["server.url", "服务器地址", "https://notes.example.com"], ["server.user", "用户名", ""]],
    host: [],
};

const intro: Record<string, string> = {
    "": "可以登录你的 Happy Note 服务器，也可以同步到你自己的存储。",
    server: "用 Happy Note 服务器的账号登录。本机保留一份笔记，和服务器自动同步；在浏览器里打开服务器写的笔记，也会同步到这里。",
    host: "这台服务器保存各设备的同步数据。其他设备在“设置 → 同步”里选择“Happy Note 服务器”，填写这台服务器的地址和账号，就能和这里的笔记自动同步。",
};
const storageIntro = "笔记先用同步密码加密，再传到你自己的存储。其他设备填写同样的存储位置和同步密码，就能得到相同的笔记。";

export const syncSection = `<h3>同步</h3>
<form class="sync-form" autocomplete="off"></form>`;

const passwordRow = (conf: any) => {
    if (conf.kind === "host") {
        return "";
    }
    const [label, autocomplete, hint] = conf.kind === "server" ?
        ["密码", "current-password", conf.has.server ? "已登录，不修改就留空" : "账号的密码"] :
        ["同步密码", "new-password", conf.has.key ? "已保存，不修改就留空" : "至少 6 个字符，忘记后无法找回"];
    return `<label class="setting"><div class="setting__name">${label}</div><input class="b3-text-field fn__flex-1" type="password" data-password autocomplete="${autocomplete}" placeholder="${hint}"></label>`;
};

/** Fills in the sync part of the settings dialog. */
export const bindSync = async (root: HTMLElement) => {
    const form = root.querySelector<HTMLFormElement>(".sync-form");
    const {conf, canHost} = await api("sync/get");
    const read = (path: string) => path.split(".").reduce((at, key) => at?.[key], conf);
    const write = (path: string, value: any) => {
        const [group, key] = path.split(".");
        conf[group][key] = value;
    };
    const row = ([path, label, hint, secret]: [string, string, string, string?]) => typeof read(path) === "boolean" ?
        `<label class="setting"><div><div>${label}</div><div class="b3-label__text">${hint}</div></div><span class="fn__flex-1"></span><input class="b3-switch" type="checkbox" data-path="${path}"${read(path) ? " checked" : ""}></label>` :
        `<label class="setting"><div class="setting__name">${label}</div><input class="b3-text-field fn__flex-1" data-path="${path}" autocomplete="${secret ? "new-password" : "off"}" spellcheck="false"
type="${secret ? "password" : "text"}" placeholder="${secret && conf.has[secret] ? "已保存，不修改就留空" : hint}" value="${escapeHtmlTextAndAttr(String(read(path) || ""))}"></label>`;
    const draw = () => {
        const kinds: [string, string][] = [["", "不同步"], ...(canHost || conf.kind === "host" ? [["host", "本机作为同步服务器"]] as [string, string][] : []),
            ["server", "Happy Note 服务器"], ["sftp", "SSH / SFTP"], ["webdav", "WebDAV"], ["s3", "S3 对象存储"]];
        const often = conf.kind === "server" ? "停止编辑 15 秒后；服务器上有新内容时，半分钟内" : "停止编辑 15 秒后，以及每 5 分钟";
        const action = conf.kind === "server" && !conf.has.server ? "登录并同步" : conf.kind ? "保存并同步" : "保存";
        form.innerHTML = `<div class="b3-label__text">${intro[conf.kind] ?? storageIntro}</div>
<label class="setting"><div class="setting__name">方式</div><select class="b3-select fn__flex-1" data-kind>${kinds.map(([value, label]) =>
            `<option value="${value}"${conf.kind === value ? " selected" : ""}>${label}</option>`).join("")}</select></label>` + (conf.kind ? `${fields[conf.kind].map(row).join("")}
${passwordRow(conf)}${conf.kind === "host" ? "" : `
<label class="setting"><div><div>自动同步</div><div class="b3-label__text">${often}</div></div><span class="fn__flex-1"></span><input class="b3-switch" type="checkbox" data-auto${conf.auto ? " checked" : ""}></label>`}` : "") + `
<div class="setting"><span class="sync-status fn__flex-1 b3-label__text"></span>${conf.kind ? '<button type="button" class="b3-button b3-button--cancel" data-clean title="删除已经没有用的旧版本，释放空间">清理旧的同步数据</button><span class="fn__space"></span>' : ""}
<button class="b3-button b3-button--text">${action}</button></div>`;
        showStatus(status);
    };
    draw();
    const collect = () => form.querySelectorAll<HTMLInputElement>("[data-path]").forEach(input =>
        write(input.dataset.path, input.type === "checkbox" ? input.checked : input.dataset.path === "sftp.port" ? Number(input.value) || 0 : input.value));
    form.addEventListener("change", event => {
        const select = event.target as HTMLSelectElement;
        if (select.dataset.kind !== undefined) {
            collect();
            conf.kind = select.value;
            draw();
        }
        event.stopPropagation(); // the dialog saves other settings on change
    });
    form.addEventListener("keydown", event => event.stopPropagation());
    form.addEventListener("submit", async event => {
        event.preventDefault();
        collect();
        conf.auto = form.querySelector<HTMLInputElement>("[data-auto]")?.checked ?? conf.auto;
        try {
            await api("sync/set", {conf, password: form.querySelector<HTMLInputElement>("[data-password]")?.value || ""});
            Object.assign(conf, (await api("sync/get")).conf);
            draw();
        } catch (error) {
            showMessage(escapeHtml((error as Error).message), 6000, "error");
            return;
        }
        if (conf.kind) {
            void syncNow();
        }
    });
    form.addEventListener("click", async event => {
        const clean = (event.target as HTMLElement).closest<HTMLButtonElement>("[data-clean]");
        if (!clean) {
            return;
        }
        ask("清理旧的同步数据", "删除同步数据里不再使用的旧版本，只保留最新的笔记。现在的笔记不受影响，但删除后无法恢复。请确认其他设备没有正在同步。", async () => {
            clean.disabled = true;
            try {
                const done = await api("sync/clean");
                showMessage(done.objects ? `清理了 ${done.objects} 个对象，释放 ${done.size}` : "没有需要清理的数据");
            } catch (error) {
                showMessage("清理失败：" + escapeHtml((error as Error).message), 8000, "error");
            }
            clean.disabled = false;
        });
    });
};

export const initSync = async (element: HTMLElement, openSettings: () => void) => {
    button = element;
    configure = openSettings;
    button.addEventListener("click", () => void syncNow());
    showStatus((await api("sync/get")).status);
};
