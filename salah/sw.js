// Keeps the page, fonts and mushaf for use without internet. The page itself is refreshed whenever the network answers.
const V='salah-2',F=["./", "adhkar.json", "app.webmanifest", "fonts.css", "hafs.ttf", "ibm-plex-sans-arabic-arabic-400-normal.woff2", "ibm-plex-sans-arabic-arabic-500-normal.woff2", "ibm-plex-sans-arabic-arabic-600-normal.woff2", "ibm-plex-sans-arabic-latin-400-normal.woff2", "ibm-plex-sans-arabic-latin-500-normal.woff2", "ibm-plex-sans-arabic-latin-600-normal.woff2", "icon-192.png", "icon-512.png", "icon-mask.png", "icon.png", "mosque.jpg", "quran.json", "reem-kufi-arabic-500-normal.woff2", "reem-kufi-arabic-600-normal.woff2", "reem-kufi-latin-500-normal.woff2", "reem-kufi-latin-600-normal.woff2"];
addEventListener('install',e=>e.waitUntil(caches.open(V).then(c=>c.addAll(F)).then(()=>skipWaiting())));
addEventListener('activate',e=>e.waitUntil(caches.keys().then(k=>Promise.all(k.filter(x=>x.startsWith('salah-')&&x!=V).map(x=>caches.delete(x)))).then(()=>clients.claim())));
addEventListener('fetch',e=>{const u=new URL(e.request.url);if(e.request.method!='GET'||u.origin!=location.origin||u.pathname.endsWith('.zip'))return;
 if(e.request.mode=='navigate')e.respondWith(fetch(e.request).then(r=>{if(r.ok){const c=r.clone();caches.open(V).then(x=>x.put('./',c))}return r}).catch(()=>caches.match('./')));
 else e.respondWith(caches.match(e.request).then(r=>r||fetch(e.request)))});
addEventListener('notificationclick',e=>{e.notification.close();e.waitUntil(clients.matchAll({type:'window'}).then(w=>w[0]?w[0].focus():clients.openWindow('./')))});
