// Databases are not supported. Their blocks keep their data and show this note.
export const avRender = async (element: Element, _protyle?: any, callback?: () => void) => {
    const blocks = element.matches?.('[data-type="NodeAttributeView"]') ? [element] :
        Array.from(element.querySelectorAll('[data-type="NodeAttributeView"]'));
    blocks.filter(item => !item.querySelector(".av-placeholder")).forEach(item => {
        item.querySelectorAll(":scope > div:not(.protyle-attr)").forEach(child => child.remove());
        item.setAttribute("data-render", "true");
        item.insertAdjacentHTML("afterbegin", `<div class="av-placeholder" contenteditable="false">数据库（这里不显示，数据保持原样）</div>`);
    });
    callback?.();
};
