import { useState } from "react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { Markdown } from "./Markdown";

interface Props {
  label: string;
  value: string;
  onChange: (v: string) => void;
  rows?: number;
  placeholder?: string;
  autoFocus?: boolean;
  dirty: boolean; // holds text not yet saved, which a stray click must not close
  onSubmit?: () => void; // Cmd or Ctrl and Enter
}

export function MarkdownEditor({ label, value, onChange, rows = 3, placeholder, autoFocus, dirty, onSubmit }: Props) {
  const [tab, setTab] = useState("write");
  return (
    <Tabs value={tab} onValueChange={setTab} data-dirty={dirty || undefined}>
      <TabsList>
        <TabsTrigger value="write" className="px-3">
          Write
        </TabsTrigger>
        <TabsTrigger value="preview" className="px-3">
          Preview
        </TabsTrigger>
      </TabsList>
      <TabsContent value="write">
        <Textarea
          aria-label={label}
          rows={rows}
          autoFocus={autoFocus}
          placeholder={placeholder}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              onSubmit?.();
            }
          }}
          className="max-h-[60vh]"
        />
      </TabsContent>
      <TabsContent value="preview" className="min-h-20 rounded-2xl border px-3 py-2">
        {value.trim() ? <Markdown text={value} /> : <p className="text-muted-foreground">Nothing to preview</p>}
      </TabsContent>
    </Tabs>
  );
}
