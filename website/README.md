# Splitway на GitHub Pages

Из корня репозитория запустите сборку с Node.js 24 и npm.

```sh
npm ci --prefix website --ignore-scripts
node website/build.mjs
```

Для просмотра откройте `website/dist/index.html` через локальный HTTP-сервер.
Например, запустите `python -m http.server 8000 --bind 127.0.0.1 --directory website/dist`
и откройте [русскую версию](http://127.0.0.1:8000/ru/).

Статьи хранятся в `docs/guides/` парами `name.md` и `name.ru.md`.
После заголовка первого уровня оставьте отдельный абзац с переключателем языка
и ссылкой на README. На сайте его заменяет общая навигация.

В настройках репозитория выберите **Settings → Pages → Source → GitHub Actions**.
Для публикации запустите **Actions → Publish Splitway website → Run workflow**
из основной ветки. Адрес сайта для canonical и sitemap задан в `website/build.mjs`.
