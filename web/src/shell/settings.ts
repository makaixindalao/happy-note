import {Dialog} from "siyuan/dialog";
import {loadAssets, setInlineStyle} from "siyuan/util/assets";
import {setReadonlyByConfig} from "siyuan/protyle/util/onGet";
import {escapeHtml} from "siyuan/util/escape";
import {resize} from "siyuan/protyle/util/resize";
import {api, state} from "./state";
import {saveSettings, settings, Settings} from "./config";
import {bindSync, syncSection} from "./sync";
import {tellTheme} from "./desktop";

// The AGPL asks that people using this over a network can get its source.
const sourceURL = "https://github.com/makaixindalao/happy-note";

export const applyAppearance = async () => {
    await loadAssets(window.siyuan.config.appearance);
    await setInlineStyle();
    tellTheme(window.siyuan.config.appearance.mode === 1);
    state.editors().forEach(editor => resize(editor.protyle));
};

const report = (r: any) => {
    const lines = [`导入完成：新增 ${r.docs} 篇文档、${r.assets} 个附件，来自 ${r.notebooks} 个笔记本。`];
    if (r.unchanged) {
        lines.push(`${r.unchanged} 个文件和已有的完全一样，没有重复导入。`);
    }
    if (r.shortcuts) {
        lines.push(`沿用了你在思源里改过的 ${r.shortcuts} 个快捷键。<a href="/">重新加载</a>后生效。`);
    }
    const list = (title: string, items: string[]) => items?.length && lines.push(
        `${title}（${items.length}）<ul>${items.slice(0, 50).map(item => `<li>${escapeHtml(item)}</li>`).join("")}${items.length > 50 ? "<li>…</li>" : ""}</ul>`);
    list("这些文件和已有内容不同，保留了现有版本", r.conflicts);
    list("加密笔记本无法导入", r.encrypted);
    list("这些文件没能导入", r.failed);
    return lines.map(line => `<div>${line}</div>`).join("");
};

export const openSettings = () => {
    const option = (value: string, label: string, now: string) => `<option value="${value}"${value === now ? " selected" : ""}>${label}</option>`;
    const toggle = (key: keyof Settings, label: string, hint: string) => `<label class="setting"><div><div>${label}</div><div class="b3-label__text">${hint}</div></div>
<span class="fn__flex-1"></span><input class="b3-switch" type="checkbox" data-key="${key}"${settings[key] ? " checked" : ""}></label>`;
    const dialog = new Dialog({
        title: "设置",
        width: "min(640px, 92vw)",
        height: "min(640px, 84vh)",
        content: `<div class="settings">
<h3>外观</h3>
<label class="setting"><div>主题</div><span class="fn__flex-1"></span><select class="b3-select" data-key="theme">${option("system", "跟随系统", settings.theme)}${option("light", "浅色", settings.theme)}${option("dark", "深色", settings.theme)}</select></label>
<label class="setting"><div>正文字号</div><span class="fn__flex-1"></span><input class="b3-text-field" type="number" min="9" max="72" data-key="fontSize" value="${settings.fontSize}"></label>
${toggle("fullWidth", "自适应宽度", "正文占满整个窗口")}
${toggle("readOnly", "只读", "防止误改，随时可以关闭")}
${toggle("spellcheck", "拼写检查", "用浏览器自带的检查")}
${syncSection}
<h3>导入思源笔记</h3>
<div class="b3-label__text">填写思源工作空间文件夹，或思源导出的 .sy.zip / data.zip 的完整路径（在运行本程序的电脑上）。只读取，不会改动原来的笔记。</div>
<div class="setting"><input class="b3-text-field fn__flex-1" data-import placeholder="例如 D:\\SiYuan"><span class="fn__space"></span><button class="b3-button b3-button--outline" data-run>导入</button></div>
<div class="import-result"></div>
<div class="setting fn__none" data-logout><div>这个浏览器已经登录，30 天不使用会自动退出</div><span class="fn__flex-1"></span><button class="b3-button b3-button--cancel">退出登录</button></div>
<h3>关于</h3>
<div class="setting"><div><div>源码</div><div class="b3-label__text">Happy Note 是开源软件，编辑器来自<a href="https://github.com/siyuan-note/siyuan" target="_blank" rel="noopener">思源笔记</a>，按 <a href="https://www.gnu.org/licenses/agpl-3.0.html" target="_blank" rel="noopener">AGPL-3.0</a> 许可证发布</div></div>
<span class="fn__space"></span><span class="fn__flex-1"></span><a class="b3-button b3-button--outline" href="${sourceURL}" target="_blank" rel="noopener">查看源码</a></div>
</div>`,
    });
    const root = dialog.element;
    root.querySelector(".settings").addEventListener("change", event => {
        const input = event.target as HTMLInputElement;
        const key = input.dataset.key as keyof Settings;
        if (!key) {
            return;
        }
        let value: any = input.type === "checkbox" ? input.checked : input.value;
        if (key === "fontSize") {
            value = Math.min(72, Math.max(9, Math.round(Number(value)) || 16));
            input.value = value;
        }
        saveSettings({[key]: value});
        if (key === "readOnly") {
            state.editors().forEach(editor => setReadonlyByConfig(editor.protyle, true));
        }
        void applyAppearance();
    });
    void bindSync(root);
    const logout = root.querySelector<HTMLElement>("[data-logout]");
    void fetch("/", {method: "HEAD"}).then(reply => logout.classList.toggle("fn__none", !reply.headers.get("X-Login")));
    logout.querySelector("button").addEventListener("click", async () => {
        await fetch("/logout", {method: "POST"});
        location.reload();
    });
    const button = root.querySelector<HTMLButtonElement>("[data-run]");
    const result = root.querySelector<HTMLElement>(".import-result");
    button.addEventListener("click", async () => {
        button.disabled = true;
        result.textContent = "正在导入…";
        try {
            result.innerHTML = report(await api("notes/import", {path: root.querySelector<HTMLInputElement>("[data-import]").value}));
        } catch (error) {
            result.textContent = "导入失败：" + (error as Error).message;
        }
        button.disabled = false;
    });
};
