import {readFileSync,writeFileSync,mkdirSync,copyFileSync,readdirSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {marked} from 'marked'

process.chdir(fileURLToPath(new URL('.',import.meta.url)))
const repo='https://github.com/SlamperBOOM/SplitWay'
const base='https://slamperboom.github.io/SplitWay/'
const docs='../docs/guides/'
const pages=new Map()
const esc=s=>s.replaceAll('&','&amp;').replaceAll('"','&quot;').replaceAll('<','&lt;')
const slugs=readdirSync(docs).filter(f=>f.endsWith('.md')&&!f.endsWith('.ru.md')).map(f=>f.slice(0,-3))
for(const ru of [false,true]){
  const t=(en,rus)=>ru?rus:en
  const lang=t('en','ru'), prefix=t('','ru/'), suffix=t('.md','.ru.md')
  const guides=t('Guides','Инструкции')
  const articles=slugs.map(slug=>{
    const md=readFileSync(docs+slug+suffix,'utf8').replaceAll('\r','')
    const [heading,nav,...body]=md.split('\n\n')
    if(!nav.includes('../../README')) throw Error('Missing language links: '+slug)
    return {slug,title:heading.slice(2),body:body.join('\n\n')}
  })
  function render(slug,title,desc,content){
    const path=slug?slug+'/':'', url=prefix+path
    const root='../'.repeat(Number(ru)+Number(!!slug))||'./'
    const home=slug?'../':'./'
    const link=root+t('ru/','')+path
    const guide=repo+'/blob/master/docs/user-guide'+suffix
    pages.set(url,`<!doctype html>
<html lang="${lang}"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${esc(title)}</title><meta name="description" content="${esc(desc)}">
<link rel="canonical" href="${base+url}">
<link rel="alternate" hreflang="en" href="${base+path}">
<link rel="alternate" hreflang="ru" href="${base}ru/${path}">
<meta property="og:title" content="${esc(title)}"><meta property="og:description" content="${esc(desc)}">
<meta property="og:url" content="${base+url}"><meta property="og:image" content="${base}banner.png">
<link rel="icon" href="${root}app.svg"><link rel="stylesheet" href="${root}style.css"></head>
<body><header><a class="brand" href="${home}"><img width="34" height="34" src="${root}app.svg" alt="">Splitway</a>
<nav><a href="${home}#features">${t("Features","Возможности")}</a><a href="${home}#guides">${guides}</a><a href="${repo}">GitHub</a><a href="${link}" lang="${t('ru','en')}">${t('RU','EN')}</a></nav></header>
<main>${content}</main><footer><a href="${repo}">GitHub</a><a href="${repo}/releases">Releases</a><a href="${repo}/issues">Issues</a><a href="${guide}">${t('User manual','Руководство пользователя')}</a><a href="${repo}/blob/master/LICENSE">GPL-3.0</a></footer></body></html>`)
  }
  const desc=t('Choose which apps, domains and IP ranges use the VPN. Connect to your own server or VPN provider on Windows 11 or Ubuntu Desktop.','Направляйте через VPN выбранные приложения, домены и диапазоны IP. Подключайтесь к своему серверу или провайдеру в Windows 11 и Ubuntu Desktop.')
  render('',t('Splitway | Split tunneling VPN client for Windows 11 and Ubuntu','Splitway | VPN-клиент с раздельным туннелированием для Windows 11 и Ubuntu'),desc,`
  <section class="hero"><div><small>Windows 11 &nbsp; / &nbsp; Ubuntu Desktop β</small>
  <h1>${t('Choose what goes through your VPN','Выберите, что пойдёт через VPN')}</h1>
  <p>${t('Splitway routes apps, domains and IP ranges through your VPN or directly. Use your own server or a provider’s configuration.','Splitway направляет трафик приложений, доменов и IP-адресов через VPN или напрямую. Для подключения нужен свой сервер или конфигурация провайдера.')}</p>
  <div class="actions"><a class="button" href="${repo}/releases">${t('Download Splitway','Скачать Splitway')} ↓</a><a href="ubuntu/">Ubuntu .deb</a></div></div>
  <a class="shot" href="${prefix?'../':''}status.png"><img src="${prefix?'../':''}status.png" width="942" height="705" alt="${t('Splitway connected over OpenVPN with 32 direct rules','Окно Splitway с активным OpenVPN и 32 правилами прямого подключения')}"></a></section>
  <section class="band" id="features"><h2>${t('Connection controls','Управление подключением')}</h2>
  <div class="grid">${[
    ['M3 12h6l6-7h6M9 12l6 7h6',t('Split tunneling','Раздельное туннелирование'),t('Choose apps, domains or IP ranges. Check which rule applies before connecting.','Задайте правила для программ, доменов и подсетей. Проверьте маршрут ещё до подключения.')],
    ['M12 2l9 4v6q0 6-9 10Q3 18 3 12V6zM8 12l3 3 5-6','Kill switch',t('If the VPN drops, Splitway blocks traffic assigned to the tunnel. Enable it per profile.','При обрыве связи Splitway блокирует трафик туннеля. Защиту можно включить для каждого профиля отдельно.')],
    ['M3 11a9 9 0 0 1 16-5l2 3m0-6v6h-6M21 13a9 9 0 0 1-16 5l-2-3m0 6v-6h6',t('Subscriptions','Подписки'),t('Import a subscription link. Server updates keep your profile settings.','Добавьте ссылку на подписку. При обновлении списка серверов настройки профилей сохранятся.')],
    ['M3 4h18v5H3zM5 9v12h14V9M10 13h4',t('Encrypted backups','Резервные копии'),t('Save profiles, keys and rules in a single password-encrypted file.','Сохраните профили, ключи и правила в одном файле, зашифрованном паролем.')]
  ].map(([icon,name,copy])=>`<div><svg aria-hidden="true" viewBox="0 0 24 24"><path d="${icon}"/></svg><h3>${name}</h3><p>${copy}</p></div>`).join('')}</div></section>
  <section class="demo"><div><h2>${t('Try a routing rule','Как работает правило')}</h2>
  <p>${t('The list contains one app, app.exe. Switch modes to see where its traffic goes.','В списке одна программа, app.exe. Переключите режим и посмотрите, куда пойдёт её трафик.')}</p>
  <fieldset><legend>${t('List type','Тип списка')}</legend>
  <label><input type="radio" name="mode" checked>${t('Whitelist','Белый список')}</label>
  <label><input type="radio" name="mode" id="black">${t('Blacklist','Чёрный список')}</label></fieldset>
  <p class="white">${t('Only app.exe uses the VPN.','Только app.exe идёт через VPN.')}</p>
  <p class="black">${t('Only app.exe connects directly.','Только app.exe подключается напрямую.')}</p>
  <a href="split-tunneling/">${t('Set up split tunneling','Настроить раздельное туннелирование')} →</a></div>
  <figure><figcaption>${t('Routing example','Пример маршрутизации')}</figcaption>
  <svg viewBox="0 0 420 258" aria-hidden="true">
  <g fill="none" stroke-width="8"><path stroke="#15171a" d="M0 130H120L200 210H420"/><path stroke="#168149" d="M0 130H120L200 50H420"/></g>
  <circle cx="120" cy="130" r="13" fill="#f0b400" stroke="#15171a" stroke-width="4"/>
  <g font-size="17" font-weight="700"><text x="20" y="106">Splitway</text><text x="218" y="32" fill="#146b3c">VPN</text><text x="218" y="192">${t('Direct','Напрямую')}</text></g>
  <g font-size="15"><text class="app" x="218" y="80">app.exe</text><text class="other" x="218" y="240">${t('Everything else','Остальной трафик')}</text></g></svg></figure></section>
  <section class="band"><h2>${t('Supported protocols','Поддерживаемые протоколы')}</h2>
  <dl><dt><a href="wireguard/">WireGuard</a> · <a href="amneziawg/">AmneziaWG</a></dt><dd>${t('Import a .conf file or an AmneziaWG profile from a vpn:// export.','Импортируйте файл .conf или профиль AmneziaWG из ссылки vpn://.')}</dd>
  <dt>OpenVPN</dt><dd>${t('Open an .ovpn file with embedded certificates.','Откройте файл .ovpn со встроенными сертификатами.')}</dd>
  <dt><a href="vless-reality/">VLESS</a> · VMess · Trojan · Shadowsocks · Hysteria2</dt><dd>${t('Paste a proxy link. VLESS supports TLS and Reality.','Вставьте ссылку на прокси. Для VLESS доступны TLS и Reality.')}</dd></dl></section>
  <section class="steps"><h2>${t('Get started','Быстрый старт')}</h2>
  <ol><li><a href="${repo}/releases">${t('Download','Скачайте установщик')}</a> ${t('for Windows 11 or install the','для Windows 11 или установите')} <a href="ubuntu/">${t('Ubuntu package','пакет Ubuntu')}</a>.</li>
  <li>${t('Open Profiles → Add profile… and select a file or paste a link.','Откройте «Профили → Добавить профиль…». Выберите файл или вставьте ссылку.')}</li>
  <li>${t('Assign a policy, select the profile on Status and click Connect.','Назначьте политику, выберите профиль на вкладке «Состояние» и нажмите «Подключить».')}</li></ol></section>
  <section class="privacy"><h2>${t('Privacy','Конфиденциальность')}</h2><p>${t('Splitway collects no telemetry. Windows protects saved keys and passwords with DPAPI. On Ubuntu, the desktop keyring stores the encryption key.','Splitway не собирает телеметрию. В Windows ключи и пароли защищает DPAPI. В Ubuntu ключ шифрования хранится в системной связке ключей.')}</p><a href="${repo}">${t('View source','Исходный код')} ↗</a></section>
  <section id="guides"><h2>${guides}</h2><div class="list">${articles.map(a=>`<a href="${a.slug}/">${esc(a.title)}<span>↗</span></a>`).join('')}</div></section>
  <section class="band"><h2>${t('Frequently asked questions','Частые вопросы')}</h2>
  ${[
    [t('Does Splitway include VPN servers?','В комплект входят VPN-серверы?'),t('No. Import a configuration from your own server or a VPN provider.','Нет. Понадобится конфигурация вашего сервера или VPN-провайдера.')],
    [t('What happens without a policy?','Куда идёт трафик без политики?'),t('Internet traffic uses the VPN by default. Local network access normally stays direct.','Интернет-трафик идёт через VPN. Доступ к локальной сети обычно остаётся прямым.')],
    [t('Do I need to reconnect after editing a rule?','Нужно ли переподключаться после правки правила?'),t('New connections use the rule within seconds. Existing connections keep their route. Switching policies reconnects the VPN.','Через несколько секунд новые соединения начнут использовать правило. Открытые соединения сохранят маршрут. Смена политики переподключит VPN.')]
  ].map(([q,a])=>`<details><summary>${q}</summary><p>${a}</p></details>`).join('')}</section>`)
  for(const {slug,title,body} of articles){
    const html=marked.parse(body)
      .replace(/<h2>([^<]+)<\/h2>/g,(_,s)=>`<h2 id="${s.toLowerCase().replaceAll(' ','-')}">${s}</h2>`)
      .replace(/href="([^"]+)"/g,(_,href)=>{
        if(href.startsWith('https://'))return _
        if(href.startsWith('../'))return 'href="'+repo+'/blob/master/'+(href.startsWith('../../')?href.slice(6):'docs/'+href.slice(3))+'"'
        return 'href="../'+href.replace(/(?:\.ru)?\.md/,'/')+'"'
      })
    const intro=html.match(/<p>([\s\S]*?)<\/p>/)[1].replace(/<[^>]+>/g,'').replace(/\s+/g,' ')
    const summary=intro.match(/^.{1,180}[.!?](?= |$)/u)?.[0] ?? intro
    render(slug,title+' | Splitway',summary,`<article><a href="../#guides">← ${guides}</a><h1>${esc(title)}</h1>${html}</article>`)
  }
}
for(const [path,html] of pages){
  for(const [,href] of html.matchAll(/<a href="([^"]+)"/g)){
    const u=new URL(href,base+path)
    if(u.origin!==new URL(base).origin || u.href===base+'status.png')continue
    const target=pages.get(u.href.split('#')[0].slice(base.length))
    if(!target || (u.hash&&!target.includes('id="'+decodeURIComponent(u.hash.slice(1))+'"')))throw Error(path+' → '+href)
  }
  mkdirSync('dist/'+path,{recursive:true})
  writeFileSync('dist/'+path+'index.html',html)
}
for(const [src,dest] of [['style.css','style.css'],['../docs/splitway-status.png','status.png'],['../tools/mkicon/app.svg','app.svg'],['../docs/splitway-banner.png','banner.png']])copyFileSync(src,'dist/'+dest)
writeFileSync('dist/sitemap.xml','<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">'+[...pages.keys()].map(p=>'<url><loc>'+base+p+'</loc></url>').join('\n')+'</urlset>')
console.log(pages.size+' pages built and links checked')

