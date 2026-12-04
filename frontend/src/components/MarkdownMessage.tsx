import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";

/**
 * Renders assistant output as safe GFM Markdown without raw HTML evaluation.
 */
export function MarkdownMessage({ content }: { content: string }) {
  return (
    <div className="gateway-markdown text-sm text-[var(--text-primary)] leading-relaxed break-words">
      <Markdown remarkPlugins={[remarkGfm]}>{content}</Markdown>
    </div>
  );
}

export default MarkdownMessage;
