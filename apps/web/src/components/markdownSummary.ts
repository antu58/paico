import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";

const parser = unified().use(remarkParse).use(remarkGfm);
const compactList = /((`+).*?\2(?!`))|(?<=[ \t])(?:[-+*]|[0-9]{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+|(?=(?:\*\*[^*]+\*\*|__[^_]+__)[ \t]*[:：]))/g;
const compactFence = /(`{3,})([A-Za-z][\w.+-]*)[ \t]+([^`]+?)\1(?!`)/g;

type MarkdownNode = {
  type: string;
  value?: string;
  alt?: string | null;
  children?: readonly MarkdownNode[];
};

function plainText(node: MarkdownNode): string {
  switch (node.type) {
    case "image":
    case "imageReference":
      return node.alt ?? "";
    case "break":
      return " ";
    case "paragraph":
    case "heading":
    case "tableCell":
    case "link":
    case "linkReference":
    case "strong":
    case "emphasis":
    case "delete":
      return node.children?.map(plainText).join("") ?? "";
    default:
      return node.value ?? node.children?.map(plainText).join(" ") ?? "";
  }
}

export function markdownSummary(source?: string | null): string {
  if (!source) return "";
  // Stored receipts may have lost line breaks. Only recover unmistakable list markers.
  const markdown = /[\r\n]/.test(source) ? source : source
    .replace(compactList, "$1")
    .replace(compactFence, "\n\n$1$2\n$3\n$1\n\n");
  return plainText(parser.parse(markdown)).replace(/file:\/\/[^\s<>]+/gi, "").replace(/\s+/g, " ").trim();
}
