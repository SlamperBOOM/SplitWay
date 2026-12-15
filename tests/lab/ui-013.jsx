import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { Profiles } from "../../frontend/src/views/Profiles";
import { setLanguage, useLang } from "../../frontend/src/i18n";
import { publish } from "./mock-013";
import "../../frontend/src/styles.css";

const noop = () => {};
const root = createRoot(document.querySelector("#root"));
function View({ add }) {
  useLang();
  return <Profiles profiles={[]} status={{state:"Disconnected"}} visible={true}
    onChanged={noop} onExpanded={noop} add={add} setAdding={noop} />;
}
const render = add => flushSync(() => root.render(<View add={add} />));
const find = selector => document.querySelector(selector);
const checks = [];
let stage;
async function check(name, predicate) {
  stage = name;
  for (let i = 0; i < 80; i++) {
    await new Promise(resolve => setTimeout(resolve, 25));
    if (predicate()) {
      if (/private-detail|example\.invalid|SUBSCRIPTION_|holds no share links/.test(document.body.innerText)) throw Error();
      checks.push(name);
      return;
    }
  }
  throw Error();
}

async function run() {
  setLanguage("ru");
  render();
  const warning = () => find(".sub-error .warn-text")?.innerText;
  const refresh = () => find(".ghead-line button.link");
  await check("legacy", () => warning() === "Сервер не вернул ссылок на профили. Проверьте срок подписки и формат ссылки у провайдера." &&
    find(".sub-error").innerText.includes(new Date(1700000000000).toLocaleDateString("ru")));
  refresh().click();
  await check("manual403", () => warning() === "Доступ запрещён. Уточните ссылку на подписку у провайдера." &&
    !find('[role="alert"]') && !refresh().disabled);
  refresh().click();
  await check("retry", () => !warning() && refresh() && !refresh().disabled);
  publish("private-detail", "SUBSCRIPTION_EXPIRED");
  await check("background", () => warning() === "Срок подписки истёк. Продлите её у провайдера и обновите снова.");
  setLanguage("en");
  await check("english", () => warning() === "Subscription expired. Renew it with your provider and refresh again.");
  publish("the server answered HTTP 429");
  await check("limit", () => warning() === "Too many requests. Try again later.");
  publish("https://example.invalid/private-detail");
  await check("unknown", () => warning() === "Could not load the subscription. Check the link and try again.");
  publish("private-detail", undefined, { revision: "mock", profileIds: [] });
  await check("tls", () => warning() === "Update blocked. Your TLS settings are unchanged.");
  render("open");
  find("#add-tab-sub").click();
  await check("form", () => find('#add-form input[type=url]'));
  const input = find('#add-form input[type=url]');
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, "https://example.invalid/mock");
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await check("input", () => find('button[form="add-form"]:enabled'));
  find('button[form="add-form"]').click();
  await check("add", () => find('#add-form [role="alert"]')?.innerText.includes("Subscription expired. Renew it with your provider and refresh again."));
  setLanguage("ru");
  await check("addRU", () => find('#add-form [role="alert"]')?.innerText.includes("Срок подписки истёк. Продлите её у провайдера и обновите снова."));
}
run().then(() => finish("pass"), () => finish("fail"));
function finish(result) {
  const body = result + ":" + checks.join(",") + ":" + (stage || "startup");
  void fetch("./result", { method: "POST", body });
}
