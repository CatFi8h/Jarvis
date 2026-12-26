// Broadcast: a system message to every reachable user (or one language),
// queued in the outbox so the sender's rate limits apply. Preview first
// (recipient count + rendered text), then confirm.
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useBroadcast } from "./api";
import { Label, PageTitle, Select } from "./ui";

type Lang = "" | "en" | "ru" | "ka";
const max = 1000;

/** codePoints counts characters the way the server does (Go runes). */
function codePoints(s: string): number {
  return Array.from(s).length;
}

export function BroadcastPage() {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const [lang, setLang] = useState<Lang>("");
  const [preview, setPreview] = useState<number>();
  const [confirm, setConfirm] = useState(false);
  const send = useBroadcast();
  const toast = useToast();
  const trimmed = text.trim();
  const valid = trimmed.length > 0 && codePoints(trimmed) <= max;

  const reset = () => setPreview(undefined);

  return (
    <div className="max-w-2xl space-y-4">
      <PageTitle>{t("admin.nav.broadcast")}</PageTitle>
      <p className="text-sm text-muted-foreground">{t("admin.broadcast.hint")}</p>
      <Label text={t("admin.broadcast.text")}>
        <textarea
          value={text}
          rows={5}
          maxLength={max}
          onChange={(e) => {
            setText(e.target.value);
            reset();
          }}
          className="rounded-md border border-border bg-background p-3 text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
      </Label>
      <p className="text-xs text-muted-foreground">
        {codePoints(text)} / {max}
      </p>
      <Label text={t("admin.broadcast.audience")}>
        <Select
          value={lang}
          onChange={(e) => {
            setLang(e.target.value as Lang);
            reset();
          }}
          className="w-48"
        >
          <option value="">{t("admin.broadcast.everyone")}</option>
          <option value="en">English</option>
          <option value="ru">Русский</option>
          <option value="ka">ქართული</option>
        </Select>
      </Label>
      <div className="flex gap-2">
        <Button
          variant="outline"
          disabled={!valid || send.isPending}
          onClick={() =>
            send.mutate(
              { text: trimmed, lang, dry_run: true },
              { onSuccess: (r) => setPreview(r.recipients) },
            )
          }
        >
          {t("admin.broadcast.preview")}
        </Button>
        <Button
          disabled={!valid || preview === undefined || preview === 0 || send.isPending}
          onClick={() => setConfirm(true)}
        >
          {t("admin.broadcast.send")}
        </Button>
      </div>
      {send.error && (
        <p role="alert" className="text-sm text-destructive">
          {send.error instanceof ApiError ? send.error.message : String(send.error)}
        </p>
      )}
      {preview !== undefined && (
        <Card className="space-y-2" aria-live="polite">
          <p className="text-sm font-medium">{t("admin.broadcast.recipients", { count: preview })}</p>
          <p className="whitespace-pre-line rounded-md bg-muted p-3 text-sm">📢 {trimmed}</p>
        </Card>
      )}
      <ConfirmDialog
        open={confirm}
        text={t("admin.broadcast.confirm", { count: preview ?? 0 })}
        confirm={t("admin.broadcast.send")}
        cancel={t("common.cancel")}
        onClose={() => setConfirm(false)}
        onConfirm={() =>
          send.mutate(
            { text: trimmed, lang },
            {
              onSuccess: (r) => {
                toast(t("admin.broadcast.queued", { count: r.recipients }), "success");
                setText("");
                reset();
              },
            },
          )
        }
      />
    </div>
  );
}
