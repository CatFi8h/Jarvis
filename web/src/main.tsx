import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "@/app/App";
import { setupI18n } from "@/i18n";
import { setupPlatform } from "@/lib/platform";
import "./index.css";

setupPlatform();
void setupI18n().then(() => {
  const root = document.getElementById("root");
  if (root) {
    createRoot(root).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  }
});
