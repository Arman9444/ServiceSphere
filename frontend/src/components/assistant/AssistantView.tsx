"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { ArrowUp, MessageSquarePlus, MessagesSquare, Square, Trash2 } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { AssistantAction, AssistantCard, AssistantMessage, Conversation, ConversationDetail, Engine } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { formatRelative } from "@/lib/format";
import { EngineBadge } from "@/components/ai/AI";
import { LogoMark } from "@/components/brand/Logo";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Segmented } from "@/components/ui/Misc";
import { ThinkingDots } from "@/components/ui/OrbitLoader";
import { ErrorState, FeatureUnavailable, Skeleton } from "@/components/ui/States";
import { cn } from "@/lib/cn";
import { langOf } from "@/components/customer/util";
import { ActionCard, CardView, ToolChips, type ToolChip } from "./AssistantCards";
import { readSSE } from "./sse";

interface ChatItem {
  key: string;
  id?: string;
  role: "user" | "assistant";
  content: string;
  cards: AssistantCard[];
  actions: AssistantAction[];
  tools: ToolChip[];
  engine?: Engine | null;
  streaming?: boolean;
  error?: string | null;
  created_at: string;
}

const LIST_KEY = ["assistant", "conversations"] as const;

const STARTERS = {
  en: [
    "My AC is not cooling — can someone come tomorrow afternoon in Dhanmondi?",
    "My laptop gets very hot and shuts down. Who can fix it this week?",
    "Compare the top-rated electricians in Mirpur.",
    "What’s the refund if I cancel a confirmed booking today?",
  ],
  bn: ["আমার এসি ঠান্ডা করছে না, কাল বিকেলে ধানমন্ডিতে কেউ আসতে পারবে?", "বাসার পানির কল লিক করছে, কালকের মধ্যে প্লাম্বার লাগবে।", "আমার পরের বুকিং কবে?"],
};

function toItem(m: AssistantMessage): ChatItem {
  return {
    key: m.id,
    id: m.id,
    role: m.role,
    content: m.content ?? "",
    cards: m.cards ?? [],
    actions: m.actions ?? [],
    tools: [],
    engine: m.engine ?? null,
    created_at: m.created_at,
  };
}

let seq = 0;
const localKey = () => `local-${Date.now().toString(36)}-${++seq}`;

async function responseError(res: Response): Promise<Error> {
  const text = await res.text().catch(() => "");
  try {
    const j = JSON.parse(text) as { error?: { message?: string } };
    if (j.error?.message) return new Error(j.error.message);
  } catch {
    /* not JSON */
  }
  if (res.status === 404 || res.status === 405 || res.status === 501) return new Error("The assistant is not available on this server yet.");
  return new Error(`The assistant could not answer (HTTP ${res.status}).`);
}

function Bubble({ item, onPick, busy }: { item: ChatItem; onPick: (t: string) => void; busy: boolean }) {
  const reduce = useReducedMotion();
  const lang = langOf(item.content);
  if (item.role === "user") {
    return (
      <motion.li initial={reduce ? false : { opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} className="flex justify-end">
        <p lang={lang} className={cn("max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md bg-ink px-4 py-2.5 text-[15px] leading-relaxed text-paper", lang === "bn" && "font-bangla")}>
          {item.content}
        </p>
      </motion.li>
    );
  }
  const thinking = item.streaming && !item.content && !item.tools.length && !item.cards.length;
  return (
    <motion.li initial={reduce ? false : { opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} className="flex gap-3">
      <span className="mt-1 inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-line bg-paper-3" aria-hidden>
        <LogoMark size={20} />
      </span>
      <div className="min-w-0 flex-1 space-y-3">
        <div className="flex items-center gap-2">
          <span className="text-xs font-medium text-muted">Assistant</span>
          <EngineBadge engine={item.engine} />
        </div>
        <ToolChips tools={item.tools} />
        {thinking && <ThinkingDots label="Thinking" />}
        {item.content && (
          <p lang={lang} className={cn("whitespace-pre-wrap text-[15px] leading-relaxed text-ink", lang === "bn" && "font-bangla")}>
            {item.content}
            {item.streaming && <span aria-hidden className="ml-0.5 inline-block h-4 w-[2px] translate-y-0.5 animate-pulse bg-tangerine" />}
          </p>
        )}
        {item.cards.map((c, i) => (
          <CardView key={`${c.type}-${i}`} card={c} onPick={onPick} disabled={busy} />
        ))}
        {item.actions.map((a) => (
          <ActionCard key={a.id} action={a} />
        ))}
        {item.error && (
          <p role="alert" className="rounded-xl border border-brick/30 bg-brick-soft/60 px-3 py-2 text-sm text-brick">
            {item.error}
          </p>
        )}
      </div>
    </motion.li>
  );
}

export function AssistantView() {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const qc = useQueryClient();
  const { user } = useSession();
  const convId = params.get("c");
  const [draft, setDraft] = useState(() => params.get("q") ?? "");
  const [lang, setLang] = useState<"en" | "bn">(() => (langOf(params.get("q") ?? "") === "bn" ? "bn" : "en"));
  const [local, setLocal] = useState<Record<string, ChatItem[]>>({});
  const [streaming, setStreaming] = useState(false);
  const [listOpen, setListOpen] = useState(false);
  const [toDelete, setToDelete] = useState<Conversation | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  const list = useQuery({ queryKey: LIST_KEY, queryFn: async () => (await api.get<Conversation[]>("/assistant/conversations")).data ?? [] });
  const unavailable = list.isError && isNotImplemented(list.error);

  const detail = useQuery({
    queryKey: ["assistant", "conversation", convId],
    queryFn: async () => (await api.get<ConversationDetail>(`/assistant/conversations/${convId}`)).data,
    enabled: Boolean(convId) && !unavailable,
    staleTime: Infinity,
  });
  const detailItems = useMemo(() => (detail.data?.messages ?? []).map(toItem), [detail.data]);
  const items = useMemo<ChatItem[]>(() => (convId ? (local[convId] ?? detailItems) : []), [convId, local, detailItems]);

  // Keep the newest message in view while streaming (only if the reader is near the bottom).
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 160) el.scrollTop = el.scrollHeight;
  }, [items]);

  useEffect(() => () => abortRef.current?.abort(), []);

  const selectConversation = (id: string | null) => {
    abortRef.current?.abort();
    const sp = new URLSearchParams(params.toString());
    sp.delete("q");
    if (id) sp.set("c", id);
    else sp.delete("c");
    const s = sp.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
    setListOpen(false);
  };

  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/assistant/conversations/${id}`),
    onSuccess: (_d, id) => {
      qc.setQueryData<Conversation[]>(LIST_KEY, (old) => (old ?? []).filter((c) => c.id !== id));
      if (id === convId) selectConversation(null);
      setToDelete(null);
    },
  });

  const patch = (cid: string, key: string, fn: (it: ChatItem) => ChatItem) =>
    setLocal((m) => ({ ...m, [cid]: (m[cid] ?? []).map((it) => (it.key === key ? fn(it) : it)) }));

  const send = async (raw: string) => {
    const text = raw.trim();
    if (!text || streaming || unavailable) return;
    setStreaming(true);
    setDraft("");
    let cid = convId;
    try {
      if (!cid) {
        const c = (await api.post<Conversation>("/assistant/conversations", {})).data;
        cid = c.id;
        qc.setQueryData<Conversation[]>(LIST_KEY, (old) => [c, ...(old ?? []).filter((x) => x.id !== c.id)]);
        setLocal((m) => ({ ...m, [c.id]: [] }));
        selectConversation(c.id);
      }
    } catch (e) {
      setStreaming(false);
      setDraft(text);
      setCreateError(errorMessage(e));
      return;
    }
    const conversation = cid!;
    const userKey = localKey();
    const botKey = localKey();
    const nowIso = new Date().toISOString();
    setLocal((m) => ({
      ...m,
      [conversation]: [
        ...(m[conversation] ?? detailItems),
        { key: userKey, role: "user", content: text, cards: [], actions: [], tools: [], created_at: nowIso },
        { key: botKey, role: "assistant", content: "", cards: [], actions: [], tools: [], streaming: true, created_at: nowIso },
      ],
    }));

    const ctrl = new AbortController();
    abortRef.current = ctrl;
    try {
      const res = await api.raw(`/assistant/conversations/${conversation}/messages`, {
        method: "POST",
        body: { content: text },
        headers: { Accept: "text/event-stream" },
        signal: ctrl.signal,
      });
      if (!res.ok) throw await responseError(res);
      const type = res.headers.get("content-type") ?? "";
      if (type.includes("text/event-stream")) {
        await readSSE(
          res,
          (msg) => {
            let data: Record<string, unknown> = {};
            try {
              data = msg.data ? (JSON.parse(msg.data) as Record<string, unknown>) : {};
            } catch {
              data = { text: msg.data };
            }
            switch (msg.event) {
              case "meta":
                // {engine, language, conversation_id}
                patch(conversation, botKey, (it) => ({ ...it, engine: (data.engine as Engine) ?? it.engine }));
                break;
              case "tool": {
                const chip: ToolChip = { name: String(data.name ?? "tool"), status: (data.status as ToolChip["status"]) ?? "running", summary: data.summary as string | undefined };
                patch(conversation, botKey, (it) => ({ ...it, tools: [...it.tools.filter((t) => t.name !== chip.name), chip] }));
                break;
              }
              case "token":
                patch(conversation, botKey, (it) => ({ ...it, content: it.content + String(data.text ?? "") }));
                break;
              case "card":
                patch(conversation, botKey, (it) => ({ ...it, cards: [...it.cards, data as unknown as AssistantCard] }));
                break;
              case "action":
                patch(conversation, botKey, (it) => ({ ...it, actions: [...it.actions, data as unknown as AssistantAction] }));
                break;
              case "done":
                patch(conversation, botKey, (it) => ({ ...it, id: (data.message_id as string) ?? it.id, streaming: false }));
                break;
              case "error":
                patch(conversation, botKey, (it) => ({ ...it, streaming: false, error: String(data.message ?? "The assistant ran into a problem.") }));
                break;
              default:
                break;
            }
          },
          ctrl.signal,
        );
      } else {
        // Non-streaming fallback: {data: {message, cards, actions}}
        // {data: {message: {id, role, content, cards, actions, engine, created_at}, cards, actions}}
        type Msg = AssistantMessage;
        const json = (await res.json()) as { data?: { message?: Msg | string; cards?: AssistantCard[]; actions?: AssistantAction[]; engine?: Engine } };
        const d = json.data ?? {};
        const message: Partial<Msg> | undefined = typeof d.message === "string" ? { content: d.message } : d.message;
        patch(conversation, botKey, (it) => ({
          ...it,
          id: message?.id ?? it.id,
          content: message?.content ?? "",
          cards: d.cards ?? message?.cards ?? [],
          actions: d.actions ?? message?.actions ?? [],
          engine: message?.engine ?? d.engine ?? it.engine,
          streaming: false,
        }));
      }
    } catch (e) {
      const aborted = e instanceof DOMException && e.name === "AbortError";
      patch(conversation, botKey, (it) => ({ ...it, streaming: false, error: aborted ? (it.content ? null : "Stopped.") : errorMessage(e) }));
    } finally {
      patch(conversation, botKey, (it) => ({ ...it, streaming: false }));
      setStreaming(false);
      abortRef.current = null;
      qc.invalidateQueries({ queryKey: LIST_KEY });
    }
  };

  const conversations = list.data ?? [];
  const current = conversations.find((c) => c.id === convId);
  const latestEngine = [...items].reverse().find((i) => i.role === "assistant" && i.engine)?.engine;

  const ConversationList = (
    <div className="flex h-full flex-col">
      <Button variant="ink" icon={<MessageSquarePlus size={16} />} className="w-full" onClick={() => selectConversation(null)} disabled={unavailable}>
        New conversation
      </Button>
      <p className="eyebrow mt-5 px-1">Recent</p>
      {list.isPending ? (
        <div className="mt-2 space-y-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-12" />
          ))}
        </div>
      ) : unavailable ? (
        <p className="mt-2 px-1 text-sm text-muted">Not available on this server yet.</p>
      ) : list.isError ? (
        <ErrorState error={list.error} className="mt-2" />
      ) : !conversations.length ? (
        <p className="mt-2 px-1 text-sm text-muted">No conversations yet.</p>
      ) : (
        <ul className="mt-2 space-y-1 overflow-y-auto">
          {conversations.map((c) => (
            <li key={c.id} className="group flex items-center gap-1">
              <button
                type="button"
                onClick={() => selectConversation(c.id)}
                aria-current={c.id === convId ? "true" : undefined}
                className={cn("min-w-0 flex-1 rounded-xl px-3 py-2 text-left transition-colors", c.id === convId ? "bg-ink text-paper" : "hover:bg-paper-2")}
              >
                <span lang={langOf(c.title)} className={cn("block truncate text-sm", langOf(c.title) === "bn" && "font-bangla")}>
                  {c.title || "Untitled conversation"}
                </span>
                <span className={cn("block font-mono text-[10.5px]", c.id === convId ? "text-paper/60" : "text-muted")}>{formatRelative(c.last_message_at ?? c.updated_at ?? c.created_at)}</span>
              </button>
              <button type="button" onClick={() => setToDelete(c)} aria-label={`Delete conversation ${c.title}`} className="rounded-full p-2 text-muted opacity-60 hover:bg-paper-2 hover:text-brick group-hover:opacity-100">
                <Trash2 size={14} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );

  return (
    <div className="flex h-[calc(100dvh-12rem)] min-h-[520px] flex-col lg:h-[calc(100dvh-8.5rem)]">
      <header className="mb-4 flex flex-wrap items-end justify-between gap-3 border-b border-line pb-4">
        <div className="min-w-0">
          <p className="eyebrow">Booking assistant</p>
          <h1 className="truncate font-display text-[2rem] leading-tight">{current?.title || "Describe it in your own words"}</h1>
        </div>
        <div className="flex items-center gap-2">
          <EngineBadge engine={latestEngine} />
          <Button variant="outline" size="sm" icon={<MessagesSquare size={15} />} className="lg:hidden" onClick={() => setListOpen(true)}>
            Conversations
          </Button>
        </div>
      </header>

      <div className="grid min-h-0 flex-1 gap-5 lg:grid-cols-[250px_minmax(0,1fr)]">
        <aside className="hidden min-h-0 lg:block" aria-label="Conversations">
          {ConversationList}
        </aside>

        <section className="flex min-h-0 flex-col rounded-[var(--radius-card)] border border-line bg-paper-3/50" aria-label="Chat">
          <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-6">
            {unavailable ? (
              <FeatureUnavailable feature="The booking assistant" endpoint="POST /api/v1/assistant/conversations/{id}/messages" />
            ) : convId && detail.isPending && !local[convId] ? (
              <div className="space-y-4">
                <Skeleton className="ml-auto h-10 w-2/3" />
                <Skeleton className="h-24 w-4/5" />
              </div>
            ) : convId && detail.isError && !local[convId] ? (
              <ErrorState error={detail.error} retry={() => void detail.refetch()} />
            ) : !items.length ? (
              <div className="mx-auto max-w-xl py-6 text-center">
                <LogoMark size={44} className="mx-auto" />
                <h2 className="mt-4 font-display text-3xl">
                  Hi {user?.full_name.split(" ")[0] ?? "there"} — what needs fixing?
                </h2>
                <p className="mt-2 text-sm text-muted">
                  Describe the problem, when and where. I search real services and real free slots. I can prepare a booking, but nothing is booked or cancelled until you press <strong>Confirm</strong>.
                </p>
                <ul className="mt-6 grid gap-2 text-left sm:grid-cols-2">
                  {STARTERS[lang].map((s) => (
                    <li key={s}>
                      <button
                        type="button"
                        onClick={() => void send(s)}
                        disabled={streaming}
                        lang={lang}
                        className={cn("h-full w-full rounded-2xl border border-line bg-paper px-4 py-3 text-left text-sm transition-colors hover:border-jade hover:bg-jade-soft/40", lang === "bn" && "font-bangla")}
                      >
                        {s}
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            ) : (
              // The live region wraps the list: role="log" on the <ol> itself would strip its
              // list semantics and orphan the <li> messages.
              <div role="log" aria-live="polite" aria-busy={streaming} aria-label="Conversation">
                <ol className="space-y-6">
                  {items.map((it) => (
                    <Bubble key={it.key} item={it} onPick={(t) => void send(t)} busy={streaming} />
                  ))}
                </ol>
              </div>
            )}
            {createError && (
              <p role="alert" className="mt-4 rounded-xl border border-brick/30 bg-brick-soft/60 px-3 py-2 text-sm text-brick">
                {createError}
              </p>
            )}
          </div>

          <form
            className="border-t border-line p-3 sm:p-4"
            onSubmit={(e) => {
              e.preventDefault();
              setCreateError(null);
              void send(draft);
            }}
          >
            <div className="flex items-end gap-2 rounded-2xl border border-line bg-paper px-3 py-2 focus-within:border-jade focus-within:ring-2 focus-within:ring-jade/20">
              <label htmlFor="assistant-input" className="sr-only">
                Message the assistant
              </label>
              <textarea
                id="assistant-input"
                ref={inputRef}
                lang={lang}
                rows={1}
                value={draft}
                disabled={unavailable}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    setCreateError(null);
                    void send(draft);
                  }
                }}
                placeholder={lang === "bn" ? "আপনার সমস্যাটি লিখুন…" : "e.g. Leaking kitchen tap, need a plumber Saturday morning in Mirpur"}
                className={cn("max-h-40 min-h-[40px] flex-1 resize-none bg-transparent py-2 text-[15px] outline-none placeholder:text-muted-2 disabled:opacity-50", lang === "bn" && "font-bangla")}
              />
              {streaming ? (
                <Button type="button" variant="outline" size="sm" icon={<Square size={13} />} onClick={() => abortRef.current?.abort()} aria-label="Stop generating">
                  Stop
                </Button>
              ) : (
                <Button type="submit" size="sm" variant="primary" disabled={!draft.trim() || unavailable} icon={<ArrowUp size={16} />} aria-label="Send message">
                  Send
                </Button>
              )}
            </div>
            <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
              <Segmented
                size="sm"
                label="Input language"
                value={lang}
                onChange={(v) => {
                  setLang(v);
                  inputRef.current?.focus();
                }}
                options={[
                  { value: "en", label: "English" },
                  { value: "bn", label: <span className="font-bangla">বাংলা</span> },
                ]}
              />
              <p className="text-[11px] text-muted">Enter to send · Shift+Enter for a new line · AI can make mistakes; bookings are re-checked on the server.</p>
            </div>
          </form>
        </section>
      </div>

      <Dialog open={listOpen} onClose={() => setListOpen(false)} title="Conversations" side="left">
        {ConversationList}
      </Dialog>
      <Dialog
        open={Boolean(toDelete)}
        onClose={() => setToDelete(null)}
        title="Delete conversation?"
        description={toDelete?.title}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setToDelete(null)}>
              Keep
            </Button>
            <Button variant="danger" loading={remove.isPending} onClick={() => toDelete && remove.mutate(toDelete.id)}>
              Delete
            </Button>
          </>
        }
      >
        <p className="text-sm text-muted">The messages are removed. Bookings made from it are not affected.</p>
        {remove.isError && <p className="mt-2 text-sm text-brick">{errorMessage(remove.error)}</p>}
      </Dialog>
    </div>
  );
}
