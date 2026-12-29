import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { Unencrypted } from "./Unencrypted";
import "./style.css";

const root = document.getElementById("root");
if (!root) throw new Error("The page has no root element");
createRoot(root).render(
  <StrictMode>
    <Unencrypted />
    <App />
  </StrictMode>,
);
