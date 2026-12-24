import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { linux } from "./api";

if (linux) document.title = "SplitWay";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
