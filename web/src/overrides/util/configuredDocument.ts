// Creating documents from the editor, for example from "((new name". SiYuan lets
// users configure where they go; here they always go below the current document.
import {documentParentID} from "./documentCreate";
import {showMessage} from "../dialog/message";
import {escapeHtml} from "./escape";
import {api} from "shell/state";

const step = (notebook: string, parentID: string | null, id: string, title = "") =>
    ({notebook, parentID, id, markdown: "", title: {format: "plain", text: title}});

export const previewConfiguredDocument = async (notebook: string, currentPath: string, _purpose: string, title?: string,
                                                _placement?: string, _reuse = false, id = Lute.NewNodeID()) =>
    ({code: 0, msg: "", data: {notebook, title: title || "", steps: [step(notebook, documentParentID(currentPath || "/"), id, title)]}}) as any;

export const createConfiguredDocument = async (input: any, options: any) => {
    const valid = () => !options.isValid || options.isValid();
    try {
        const title = input.title || "未命名";
        if (input.reuse) {
            const children = await api<any[]>("tree/children", {notebook: input.notebook, parent: input.contextID || ""});
            const found = children.find(item => item.title === title);
            if (found) {
                if (valid()) {
                    options.onCreated(found.id, title);
                }
                return;
            }
        }
        const made = await api("filetree/createDocByParent", step(input.notebook, input.contextID, input.id || Lute.NewNodeID(), title));
        if (valid()) {
            options.onCreated(made.id, title);
        }
    } catch (error) {
        showMessage(escapeHtml((error as Error).message), 0, "error");
    }
};

export const withDocumentSelection = (_notebooks: string[], submit: (selection?: any) => Promise<any>) => submit();
export const clearDocumentCreationPlans = (_notebook: string) => undefined as void;
