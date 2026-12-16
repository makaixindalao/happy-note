// The settings SiYuan's editor reads from window.siyuan.config. Values follow
// SiYuan's defaults; only a few can be changed here.
import {Constants} from "siyuan/constants";
import {DEFAULT_ASSET_OPEN} from "siyuan/editor/assetOpen";

const SETTINGS = "happy-note-settings";

export interface Settings {
    theme: "light" | "dark" | "system";
    fontSize: number;
    fullWidth: boolean;
    readOnly: boolean;
    spellcheck: boolean;
    sideWidth: number;
    showInfo: boolean;
}

export const defaults: Settings = {
    theme: "system", fontSize: 16, fullWidth: false, readOnly: false, spellcheck: false, sideWidth: 260, showInfo: true,
};

export let settings: Settings = {...defaults};

export const saveSettings = (change: Partial<Settings>) => {
    settings = {...settings, ...change};
    window.siyuan.storage[SETTINGS] = settings;
    void fetch("/api/storage/setLocalStorageVal", {
        method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({key: SETTINGS, val: settings}),
    });
    applyToConfig(window.siyuan.config);
};

const applyToConfig = (config: any) => {
    config.appearance.modeOS = settings.theme === "system";
    config.appearance.mode = settings.theme === "dark" ||
        settings.theme === "system" && matchMedia("(prefers-color-scheme: dark)").matches ? 1 : 0;
    Object.assign(config.editor, {
        fontSize: settings.fontSize, fullWidth: settings.fullWidth, readOnly: settings.readOnly, spellcheck: settings.spellcheck,
    });
};

/** View state the editor keeps between runs, with defaults for what is missing. */
export const initStorage = (saved: Record<string, any>) => {
    settings = {...defaults, ...saved[SETTINGS]};
    const C = Constants as any;
    const base: Record<string, any> = {
        [C.LOCAL_FILEPOSITION]: {}, [C.LOCAL_DIALOGPOSITION]: {}, [C.LOCAL_FONTSTYLES]: [], [C.LOCAL_EMOJIS]: {currentTab: "emoji"},
        [C.LOCAL_CODELANG]: "", [C.LOCAL_OUTLINE]: {keepCurrentExpand: false}, [C.LOCAL_ZOOM]: 1, [C.LOCAL_FILESPATHS]: [],
        [C.LOCAL_SEARCHDATA]: {page: 1, sort: 0, group: 0, hasReplace: false, method: 0, hPath: "", idPath: [], k: "", r: "", types: {}, replaceTypes: {}},
        [C.LOCAL_SEARCHKEYS]: {keys: [], replaceKeys: []}, [C.LOCAL_IMAGES]: {file: "1f4c4", note: "1f5c3", folder: "1f4d1"},
        [C.LOCAL_PLUGIN_DOCKS]: {}, [C.LOCAL_PLUGINTOPUNPIN]: [], [C.LOCAL_LAYOUTS]: [], [C.LOCAL_CLOSED_TABS]: [],
        [C.LOCAL_DAILYNOTEID]: "", [C.LOCAL_MOVE_PATH]: {keys: [], k: ""}, [C.LOCAL_AI]: [], [C.LOCAL_FLASHCARD]: {fullscreen: false},
        [C.LOCAL_EXPORTIMG]: {keepFold: false, watermark: false}, [C.LOCAL_EXPORTWORD]: {removeAssets: false, mergeSubdocs: false},
        [C.LOCAL_HISTORY]: {notebookId: "%", type: 0, operation: "all", sideWidth: "256px", sideDocWidth: "256px"},
    };
    delete base.undefined;
    return {...base, ...saved};
};

const keymap = (custom: any) => {
    const map = JSON.parse(JSON.stringify(Constants.SIYUAN_KEYMAP));
    // A keymap imported from SiYuan keeps the user's own shortcuts.
    const merge = (to: any, from: any) => Object.keys(from || {}).forEach(key => {
        if (typeof from[key]?.custom === "string" && to[key]) {
            to[key].custom = from[key].custom;
            if (from[key].bindings) { // several shortcuts for one action
                to[key].bindings = from[key].bindings;
            }
        } else if (to[key] && typeof from[key] === "object" && typeof to[key].custom !== "string") {
            merge(to[key], from[key]);
        }
    });
    merge(map, custom);
    return map;
};

export const buildConfig = (lang: string, customKeymap: any) => {
    const config: any = {
        readonly: false, lang, cloudRegion: 1, ocr: {},
        appearance: {
            mode: 0, modeOS: true, lang, langs: [], themeLight: "daylight", themeDark: "midnight", lightThemes: [], darkThemes: [],
            themeVer: "", icon: "litheness", icons: [], iconVer: "", themeJS: false, codeBlockThemeLight: "github", codeBlockThemeDark: "base16/dracula",
            hideToolbar: false, hideStatusBar: false, closeButtonBehavior: 0, notifications: {formatPainterTip: true, selectAllTip: true, selectAllIncompleteTip: true}, pdfTheme: {light: "light", dark: "dark"},
            globalFontFamilies: [], bodyGradient: false, statusBar: {},
        },
        editor: {
            cursorSurroundingLines: 0, fontSize: 16, fontSizeScrollZoom: false, fontFamilies: [], codeFontFamilies: [], fontFamily: "",
            codeSyntaxHighlightLineNum: false, codeTabSpaces: 0, codeLineWrap: false, codeLigatures: false, displayBookmarkIcon: true,
            displayNetImgMark: true, displayImgName: false, displayImgTitleAbove: false, displayImgAlt: false, pageScrollButtons: false,
            backlinkHideReference: false, databaseShowIcon: true, databaseShowRelationIcon: true, databaseAttrShow: false, databaseAttrClickMode: 0,
            databaseAttrViewMode: 0, databaseAttrHideEmpty: false, databaseAttrUseTabs: true, databaseAttrLayout: 1,
            generateHistoryInterval: 10, historyRetentionDays: 30, emoji: [], virtualBlockRef: false, virtualBlockRefExclude: "",
            virtualBlockRefInclude: "", checkBlockRef: false, blockRefDynamicAnchorTextMaxLen: 96, localFileOpenConfirmation: "all",
            assetOpen: DEFAULT_ASSET_OPEN, plantUMLServePath: "", fullWidth: false, katexMacros: "{}", readOnly: false,
            embedBlockBreadcrumb: false, globalBreadcrumb: false, hideBreadcrumbIcons: false, embedBlockBreadcrumbParentPath: true,
            listLogicalOutdent: false, listItemDotNumberClickFocus: true, mindmapDefaultNodeShape: "", floatWindowMode: 0, floatWindowDelay: 620,
            keepLoadedContent: false, dynamicLoadBlocks: 192, justify: false, rtl: false, spellcheck: false, spellcheckLanguages: ["en-US"],
            hashTagSearch: true, autoCloseRefBrackets: false, backlinkExpandCount: 8, backmentionExpandCount: -1, backlinkContainChildren: true,
            backlinkShowBottom: false, backlinkSort: 2, backmentionSort: 2, headingNumber: false, headingNumberFormat: "", headingEmbedMode: 0,
            pasteURLAutoConvert: false, mathDelimiterCompatibility: true, dragHTMLFileToIframe: false, allowHTMLBLockScript: false,
            allowSVGScript: false, autoDirection: false, blockGutterMode: 0,
            markdown: {
                inlineAsterisk: true, inlineUnderscore: true, inlineSup: true, inlineSub: true, inlineTag: true, inlineMath: true,
                inlineStrikethrough: true, inlineFullWidthStrikethrough: false, blockFullWidthTaskList: true, inlineMark: true, codeBlockMiddleDot: true,
            },
        },
        fileTree: {
            alwaysSelectOpenedFile: false, openFilesUseCurrentTab: false, closeTabOnDoubleClick: false, restoreDocPosition: true,
            boxDocEnabled: false, useSVGDefaultIcon: true, sort: 6, maxListCount: 512, maxOpenTabCount: 8, allowCreateDeeper: true,
            noSplitScreenWhenOpenTab: true, removeDocWithoutConfirm: false, parentDocTitleClickMode: 0,
        },
        export: {
            headingNumber: false, paragraphBeginningSpace: false, addTitle: true, blockRefMode: 4, blockEmbedMode: 1, blockRefTextLeft: "",
            blockRefTextRight: "", tagOpenMarker: "#", tagCloseMarker: "#", fileAnnotationRefMode: 0, imageWatermarkStr: "", imageWatermarkDesc: "",
        },
        system: {
            workspaceDir: "", dataDir: "", homeDir: "", container: "std", os: "windows", osPlatform: "windows", kernelVersion: Constants.SIYUAN_VERSION,
            safeMode: false, disabledFeatures: [], networkServe: false, microsoftDefenderExcluded: true,
        },
        search: {limit: 64, caseSensitive: false, document: true, name: true, alias: true, memo: true},
        sync: {enabled: false, provider: 0, mode: 0, s3: {}, webdav: {}},
        repo: {key: ""}, ai: {}, bazaar: {trust: false}, flashcard: {}, graph: {}, snippet: {enabledCSS: false, enabledJS: false}, account: {},
        tag: {}, stat: {}, api: {token: ""}, publish: {enable: false}, uiLayout: {left: {data: []}, right: {data: []}, bottom: {data: []}},
        keymap: keymap(customKeymap),
    };
    applyToConfig(config);
    return config;
};
