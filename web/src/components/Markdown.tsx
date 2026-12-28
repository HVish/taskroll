import { useId, useMemo } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { cn } from "@/lib/utils";

// Anybody who can write to the tracker writes this text, so it is rendered
// as untrusted: markup in it shows as the characters it is (react-markdown
// builds elements, and no plugin here parses HTML), a link goes to the web,
// a mail address or this page and nowhere else, and an image is a link,
// because loading one would tell its host who reads the task.
const ALLOWED = /^(https?:\/\/|mailto:|#)/i;
const allowedUrl = (url: string) => (ALLOWED.test(url) ? url : "");

interface Node {
  type: string;
  alt?: string | null;
  children?: Node[];
}

function imagesAsLinks() {
  const walk = (node: Node, inLink: boolean) => {
    for (const child of node.children ?? []) {
      if (child.type === "image" || child.type === "imageReference") {
        const text = { type: "text", value: child.alt || "image" };
        // A link cannot hold a link, so an image inside one is its text.
        if (inLink) Object.assign(child, text);
        else Object.assign(child, { type: child.type === "image" ? "link" : "linkReference", children: [text] });
      } else {
        walk(child, inLink || child.type === "link" || child.type === "linkReference");
      }
    }
  };
  return (tree: Node) => walk(tree, false);
}

const PLUGINS = [remarkGfm, imagesAsLinks];

export function Markdown({ text, className }: { text: string; className?: string }) {
  // Footnotes make ids, which must differ between the texts on one page.
  const prefix = "md" + useId().replace(/\W/g, "") + "-";
  const rehype = useMemo(() => ({ clobberPrefix: prefix }), [prefix]);
  return (
    <div className={cn("markdown", className)}>
      <ReactMarkdown
        remarkPlugins={PLUGINS}
        remarkRehypeOptions={rehype}
        urlTransform={allowedUrl}
        disallowedElements={["img"]}
        components={{
          a: ({ node: _, href, children, ...rest }) => {
            if (!href) return <span>{children}</span>;
            const outside = !href.startsWith("#");
            return (
              <a {...rest} href={href} {...(outside && { target: "_blank", rel: "noopener noreferrer" })}>
                {children}
              </a>
            );
          },
        }}
      >
        {text}
      </ReactMarkdown>
    </div>
  );
}
