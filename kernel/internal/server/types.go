package server

var typeAbbr = map[string]string{
	"NodeDocument": "d", "NodeHeading": "h", "NodeList": "l", "NodeListItem": "i", "NodeCodeBlock": "c", "NodeMathBlock": "m",
	"NodeTable": "t", "NodeBlockquote": "b", "NodeSuperBlock": "s", "NodeParagraph": "p", "NodeHTMLBlock": "html",
	"NodeBlockQueryEmbed": "query_embed", "NodeAttributeView": "av", "NodeIFrame": "iframe", "NodeWidget": "widget",
	"NodeThematicBreak": "tb", "NodeVideo": "video", "NodeAudio": "audio", "NodeCustomBlock": "custom", "NodeCallout": "callout",
	"NodeTabs": "tabs", "NodeTabItem": "tab", "NodeMindmap": "mindmap", "NodeMindmapItem": "mindmap_item",
}
