import React, { useMemo, useRef, useState } from "react";
import { AtSign, Send, Sparkles, X } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { useT } from "../../../lib/i18n";
import { useAgentDrawerStore } from "../../agent/useAgentDrawerStore";
import { useAgentStore } from "../../agent/useAgentStore";
import { formatTimecode } from "../core/timelineMath";
import { useEditorStore } from "../useEditorStore";

interface MentionCandidate {
  token: string;
  label: string;
  detail: string;
}

export const MagicPopover: React.FC = () => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const [open, setOpen] = useState(false);
  const playheadMs = useEditorStore((s) => (open ? s.playheadMs : 0));
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);

  const [prompt, setPrompt] = useState("");
  const inputRef = useRef<HTMLTextAreaElement>(null);

  const doc = snapshot?.document;

  const candidates = useMemo<MentionCandidate[]>(() => {
    const out: MentionCandidate[] = [];
    if (!open || !doc) return out;
    out.push({
      token: "@playhead",
      label: "@playhead",
      detail: formatTimecode(playheadMs, doc.fps),
    });
    for (const tr of doc.tracks) {
      for (const cl of tr.clips) {
        const safeName = cl.name.replace(/\s+/g, "_");
        out.push({
          token: `@${cl.id}`,
          label: `@${safeName} (${cl.id})`,
          detail: `${tr.id} · ${formatTimecode(cl.start_ms, doc.fps)}`,
        });
      }
    }
    for (const mb of doc.media_bin) {
      out.push({
        token: `@media:${mb.id}`,
        label: `@${mb.name}`,
        detail: t("editor.magic.binDetail", { id: mb.id }),
      });
    }
    return out;
  }, [open, doc, playheadMs, t]);

  const mentionMatch = open ? prompt.match(/(?:^|\s)@([^\s]*)$/) : null;
  const filteredMentions = useMemo(() => {
    if (!open || !mentionMatch) return [];
    const q = mentionMatch[1].toLowerCase();
    return candidates
      .filter((c) => c.token.toLowerCase().includes(q) || c.label.toLowerCase().includes(q))
      .slice(0, 8);
  }, [open, candidates, mentionMatch]);

  const insertMention = (token: string) => {
    const replaced = prompt.replace(/(^|\s)@[^\s]*$/, `$1${token} `);
    setPrompt(replaced);
    inputRef.current?.focus();
  };

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault();
    const raw = prompt.trim();
    if (!raw || !snapshot) return;

    const curPlayheadMs = useEditorStore.getState().playheadMs;
    const contextHeader = `[Video Editor Context: project_id=${snapshot.record.id}, revision=${snapshot.document.revision}, playhead_ms=${curPlayheadMs} (${formatTimecode(curPlayheadMs, snapshot.document.fps)}), selected_clip_ids=${selectedClipIds.join(",") || "none"}]`;
    const fullPrompt = `${raw}\n\n${contextHeader}\n(Use editor_* MCP tools directly on project_id="${snapshot.record.id}".)`;

    useAgentDrawerStore.getState().setActiveTab("chat");
    useAgentDrawerStore.getState().setChatView("chat");
    useAgentDrawerStore.getState().openPanel();
    useAgentStore.getState().setPrompt(fullPrompt);
    setPrompt("");
    setOpen(false);
    await useAgentStore.getState().sendPrompt();
  };

  return (
    <div className="editor-magic-wrap">
      <button
        type="button"
        className={`editor-magic-pill ${open ? "editor-magic-pill--open" : ""}`}
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
      >
        <Sparkles size={13} />
        <span>{t("editor.magic.button")}</span>
      </button>

      {open && (
        <form
          className="editor-magic-popover"
          role="dialog"
          aria-label={t("editor.magic.title")}
          onSubmit={(e) => void handleSend(e)}
        >
          <div className="editor-magic-popover__header">
            <span className="editor-magic-popover__title">
              <Sparkles size={13} />
              <span>{t("editor.magic.title")}</span>
            </span>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              iconOnly
              onClick={() => setOpen(false)}
              aria-label={t("dialog.close")}
            >
              <X size={13} />
            </Button>
          </div>

          <textarea
            ref={inputRef}
            className="editor-magic-popover__input"
            rows={3}
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder={t("editor.magic.placeholder")}
            autoFocus
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
                void handleSend(e);
              } else if (e.key === "Escape") {
                setOpen(false);
              }
            }}
          />

          {filteredMentions.length > 0 && (
            <div className="editor-magic-mentions" role="listbox">
              {filteredMentions.map((m) => (
                <button
                  key={m.token}
                  type="button"
                  className="editor-magic-mention-item"
                  onClick={() => insertMention(m.token)}
                >
                  <span className="editor-magic-mention-item__label">
                    <AtSign size={11} />
                    <span>{m.label}</span>
                  </span>
                  <span className="editor-magic-mention-item__detail">{m.detail}</span>
                </button>
              ))}
            </div>
          )}

          <div className="editor-magic-popover__footer">
            <button
              type="button"
              className="editor-magic-hint-btn"
              onClick={() => {
                const spacer = prompt && !prompt.endsWith(" ") ? " " : "";
                setPrompt(prompt + spacer + "@");
                inputRef.current?.focus();
              }}
            >
              <AtSign size={12} />
              <span>{t("editor.magic.insertRef")}</span>
            </button>

            <Button type="submit" variant="primary" size="xs" disabled={!prompt.trim()}>
              <Send size={12} />
              <span>{t("editor.magic.send")}</span>
            </Button>
          </div>
        </form>
      )}
    </div>
  );
};
