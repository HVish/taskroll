import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { setNonce } from "get-nonce";
import { TooltipProvider } from "@/components/ui/tooltip";
import { ApprovePage } from "@/components/ApprovePage";
import { APPROVE_PATH } from "@/lib/route";
import { applyColor, applyTheme } from "@/lib/theme";
import { App } from "./App";
import "./index.css";

// Radix injects a <style> element for scroll locking; the page's
// Content-Security-Policy admits it only with this request's nonce.
const nonce = document.querySelector<HTMLMetaElement>('meta[name="taskroll-nonce"]')?.content;
if (nonce && !nonce.startsWith("{{")) setNonce(nonce);

applyTheme();
applyColor();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <TooltipProvider>
      {window.location.pathname === APPROVE_PATH ? <ApprovePage /> : <App />}
    </TooltipProvider>
  </StrictMode>,
);
