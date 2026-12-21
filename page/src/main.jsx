import "@fontsource-variable/inter";
import "@fontsource-variable/geist-mono";
// written by `npm run build:css` from src/app.css
import "../public/dist/tailwind.css";
import { createRoot } from "react-dom/client";
import { Toast } from "@heroui/react";
import App from "./App.jsx";

// HeroUI needs no provider; the toast region is mounted once for the whole page
createRoot(document.getElementById("root")).render(
  <>
    <Toast.Provider />
    <App />
  </>,
);
