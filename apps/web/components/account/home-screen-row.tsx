"use client";

import { toast } from "@omniflow/ui/toast";
import { Smartphone } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { useMiniApp } from "@/components/account/miniapp";
import { canAddToHomeScreen, promptAddToHomeScreen } from "@/lib/tma";

/**
 * Puts the panel's icon on the phone's home screen, through Telegram.
 *
 * It is drawn only where pressing it does something: inside Telegram, on a
 * client that can add the icon, while the icon is not there yet. Looks like a
 * row of the settings group above it, without the arrow, because it acts
 * instead of leading somewhere.
 */
export function HomeScreenRow() {
  const translate = useTranslations("account.account.hub");
  const { inMiniApp } = useMiniApp();
  const [offered, setOffered] = useState(false);
  const stopListening = useRef<() => void>(() => undefined);

  useEffect(() => {
    if (!inMiniApp) {
      return;
    }
    let current = true;
    void canAddToHomeScreen().then((can) => {
      if (current) {
        setOffered(can);
      }
    });
    return () => {
      current = false;
      stopListening.current();
    };
  }, [inMiniApp]);

  if (!offered) {
    return null;
  }
  return (
    <button
      className="flex w-full items-center gap-3 rounded-xl border border-border bg-card px-4 py-3.5 text-left transition-colors hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2"
      onClick={() => {
        stopListening.current();
        stopListening.current = promptAddToHomeScreen(() => {
          setOffered(false);
          toast.success(translate("homeScreenAdded"));
        });
      }}
      type="button"
    >
      <Smartphone aria-hidden className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1">
        <span className="block font-semibold text-[15px]">{translate("homeScreen")}</span>
        <span className="mt-0.5 block text-[12px] text-subtle-foreground leading-snug">
          {translate("homeScreenHint")}
        </span>
      </span>
    </button>
  );
}
