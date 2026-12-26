'use strict';
const language = localStorage.getItem('admin-language') || 'en';
const words = new Map();
function translate(text) {
  return words.get(text) || text;
}
function panelError(status,problem,path) {
  if (problem.row) return Error(t('Import cancelled. Check row')+' '+problem.row);
  if (status===412) return Error(t('Someone changed this record. Copy your edits, then refresh.'));
  if (status===413) return Error(t('Too much data for this operation. Narrow the selection.'));
  if (problem.error==='mfa_required') return Error(t('Enter a new authenticator code.'));
  if (status===401 && (!path.startsWith('/auth/') || path==='/auth/security')) location.reload();
  if (problem.fields) return Error(t('Check the value')+' · '+Object.keys(problem.fields).map(label).join(', '));
  return Error(t(({
    400:'Check the field types and formats.',
    401:'Check your credentials and use a fresh code.',
    403:'Your role cannot perform this action.',
    404:'Record no longer available. Refresh the list.',
    409:'These values are already in use.',
    422:'Check the username and password requirements.',
    429:'Too many attempts. Wait one minute.'
  })[status] || 'Request failed. Check your values and refresh before retrying.'));
}
const send = (path,values,method='POST') => request(path,method,JSON.stringify(values));
let query = new URLSearchParams();
function recordPath(page) {
  return '/records?'+new URLSearchParams([...query,['page',page]]);
}
function suggest(node,field) {
  const list=document.createElement('datalist');
  list.id='choices-'+field;
  node.setAttribute('list',list.id);
  node.inputMode='numeric';
  el('fields').append(list);
  let timer;
  node.onfocus=node.oninput=()=>{
    clearTimeout(timer);
    const q=node.value;
    if (q && !/^[1-9][0-9]{0,18}$/.test(q)) return;
    timer=setTimeout(async()=>{
      try {
        const ids=await request('/references/'+field+'?q='+q);
        if (node.value===q) list.replaceChildren(...ids.map(id=>new Option(id,id)));
      } catch (e) { notice(e.message,true); }
    },200);
  };
}
async function openWorkspace() {
  const security=await request('/auth/security');
  el('login').reset();
  el('login').hidden=true;
  el('exit').hidden=false;
  if (!security.mfa) {
    el('enrollment').hidden=false;
    el('confirmPassword').focus();
    return;
  }
  model=await request('/model');
  el('title').textContent=label(model.name);
  el('company').textContent=model.workspace;
  el('company').hidden=!model.workspace;
  el('download').hidden=!model.permissions.includes('export');
  el('upload').hidden=!model.permissions.includes('import');
  el('transfer').hidden=el('download').hidden && el('upload').hidden;
  el('role').textContent=model.username+' · '+t(label(model.role));
  document.querySelector('[data-page=team]').hidden=!model.permissions.includes('team');
  document.querySelector('[data-page=history]').hidden=!model.permissions.includes('audit');
  for (const f of ['id',...model.fields.map(f=>f.name)]) {
    for (const id of ['filter','sort']) el(id).add(new Option(label(f),f));
  }
  buildFields();
  el('workspace').hidden=false;
  await refresh();
}
const input = id => el(id).value;
function memberRow(m) {
  const row=document.createElement('form'), user=document.createElement('b'), badge=document.createElement('small');
  row.className='row';
  user.textContent=m.username;
  badge.textContent=m.disabled?t('Disabled'):m.mfa?'MFA':t('Setup pending');
  row.append(user,badge);
  if (m.role==='owner') {
    row.append(t('Owner'));
    return row;
  }
  const role=document.createElement('select'), save=document.createElement('button'), status=document.createElement('button');
  role.setAttribute('aria-label',t('Role')+' · '+m.username);
  for (const opt of el('newRole').options) role.add(new Option(opt.textContent,opt.value));
  role.value=m.role;
  save.disabled=true;
  role.onchange=()=>{ save.disabled=role.value===m.role; };
  save.textContent=t('Save');
  status.textContent=t(m.disabled?'Enable':'Disable');
  row.append(role,save,status);
  row.onsubmit=e=>{
    e.preventDefault();
    const toggle=e.submitter===status;
    if (!confirm(t('Change access and end active sessions?')+' '+m.username)) return;
    run(async()=>{
      await send('/team',{username:m.username,role:toggle?m.role:role.value,disabled:toggle?!m.disabled:m.disabled},'PUT');
      await members();
      notice(t('Changes saved'));
    });
  };
  return row;
}
let after='';
async function members(more=false) {
  if (!more) await profiles();
  const data=await request('/team?after='+encodeURIComponent(more?after:''));
  if (!more) el('members').replaceChildren();
  el('members').append(...data.slice(0,20).map(memberRow));
  el('more').hidden=data.length<=20;
  after=data[19]?.username;
}
async function activity() {
  const stats=await request('/stats');
  el('stats').replaceChildren();
  for (const [key,title] of Object.entries({total:'Total records',created:'Created · 24 h',updated:'Edited · 24 h',removed:'Deleted · 24 h'})) {
    const card=document.createElement('div'), count=document.createElement('b');
    count.textContent=stats[key].toLocaleString(language);
    card.append(t(title),count);
    el('stats').append(card);
  }
  const events=await request('/audit');
  el('events').replaceChildren();
  const actions={profile:'Create role',links:'Related records',POST:'Record created',PUT:'Changes saved',DELETE:'Record deleted',owner:'Owner',invite:'Create account',role:'Role',enable:'Enable',disable:'Disable'};
  for (const event of events) {
    const row=document.createElement('div');
    row.className='row';
    const [verb,role]=event.Action.split('.');
    const action=t(actions[verb] || verb)+(role?' · '+t(label(role)):'');
    for (const text of [new Date(event.At).toLocaleString(language),event.Actor,action,event.Target]) {
      const col=document.createElement(row.childElementCount?'span':'time');
      col.textContent=text;
      row.append(col);
    }
    el('events').append(row);
  }
}
function bind(id,task) {
  el(id).onsubmit=e=>{e.preventDefault();run(task);};
}
function init() {
  localize();
  initTools();
  let ticket, recovery=false;
  el('recover').onclick=()=>{
    recovery=!recovery;
    el('recover').textContent=t(recovery?'Sign in':'Use recovery code');
    el('login').querySelector('.primary').textContent=t(recovery?'Reset two-step verification':'Sign in');
    document.querySelector('[for=otp]').textContent=t(recovery?'Recovery code':'Authenticator code');
    el('otp').required=recovery;
    el('otp').inputMode=recovery?'text':'numeric';
    el('otp').value='';
    el('login').querySelector('.hint').hidden=recovery;
  };
  bind('login',async()=>{
    await send(recovery?'/auth/mfa/recover':'/auth/login',{username:input('user'),password:input('password'),code:input('otp')});
    if (recovery) return location.reload();
    await openWorkspace();
  });
  bind('start',async()=>{
    const data=await send('/auth/mfa/start',{password:input('confirmPassword')});
    ticket=data.ticket;
    el('secret').textContent=data.secret;
    el('start').reset();
    el('start').hidden=true;
    el('confirm').hidden=false;
    el('code').focus();
  });
  bind('confirm',async()=>{
    const data=await send('/auth/mfa/confirm',{ticket,code:input('code')});
    ticket=null;
    el('secret').textContent='';
    el('exit').hidden=el('confirm').hidden=true;
    el('rescue').hidden=false;
    el('backup').textContent=data.recovery_code;
  });
  el('continue').onclick=()=>location.reload();
  el('exit').onclick=()=>run(async()=>{await request('/auth/logout','POST');location.reload();});
  bind('security',async()=>{
    await send('/auth/password',{current_password:input('old'),new_password:input('replacement'),code:input('token')});
    location.reload();
  });
  bind('invite',async()=>{
    await send('/team',{username:input('newUser'),password:input('newPassword'),role:input('newRole')});
    el('invite').reset();
    await members();
    notice(t('Account created'));
  });
  el('more').onclick=()=>run(()=>members(true));
  el('filter').onchange=()=>{el('equals').disabled=!input('filter');};
  bind('filters',async()=>{
    query=new URLSearchParams({q:input('search'),field:input('filter'),value:input('filter')?input('equals'):'',sort:input('sort'),dir:input('direction')});
    cursors=['0'];
    await refresh();
  });
  el('filters').onreset=()=>{el('equals').disabled=true;setTimeout(()=>el('filters').requestSubmit(),0);};
  const tabs=document.querySelectorAll('[data-page]');
  for (const tab of tabs) tab.onclick=()=>run(async()=>{
    const id=tab.dataset.page;
    if (id==='team') await members();
    if (id==='history') await activity();
    for (const other of tabs) {
      other.setAttribute('aria-current',String(tab===other));
      el(other.dataset.page).hidden=tab!==other;
    }
  });
  // Restore a valid secure session without storing credentials in JavaScript.
  run(async()=>{
    const response=await fetch('/auth/me',{redirect:'error'});
    if (response.ok) await openWorkspace();
    else if (response.status!==401) throw panelError(response.status,{},'/auth/me');
  });
}
document.addEventListener('DOMContentLoaded',init);

function localize() {
  const lang=['en','kk','ru'].includes(language)?language:'en';
  document.documentElement.lang=lang;
  el('language').value=lang;
  el('language').onchange=()=>{
    localStorage.setItem('admin-language',input('language'));
    location.reload();
  };
  const root=document.documentElement;
  root.dataset.theme=localStorage.getItem('admin-theme')||'auto';
  el('theme').onclick=()=>{
    const dark=getComputedStyle(root).colorScheme==='dark' || (root.dataset.theme==='auto' && matchMedia('(prefers-color-scheme: dark)').matches);
    root.dataset.theme=dark?'light':'dark';
    localStorage.setItem('admin-theme',root.dataset.theme);
  };
  if (lang==='en') return;
  for (const line of translations.trim().split('\n')) {
    const [en,kk,ru]=line.split('|');
    words.set(en,lang==='kk'?kk:ru);
  }
  for (const node of document.querySelectorAll('label, h1, h2, button, span, option, p, summary, .hint')) {
    if (!node.childElementCount) node.textContent=t(node.textContent);
  }
  for (const attr of ['placeholder','aria-label']) {
    for (const node of document.querySelectorAll('['+attr+']')) node.setAttribute(attr,t(node.getAttribute(attr)));
  }
}
const translations=`
Language|Тіл|Язык
Theme|Тақырып|Тема
Sign in|Кіру|Войти
Sign out|Шығу|Выйти
Username|Пайдаланушы аты|Имя пользователя
Password|Құпиясөз|Пароль
Authenticator code|Аутентификатор коды|Код из приложения
Leave blank on your first sign-in.|Алғаш кіргенде бос қалдырыңыз.|При первом входе оставьте поле пустым.
Use recovery code|Қалпына келтіру кодын қолдану|Ввести резервный код
Reset two-step verification|Екі сатылы тексеруді қалпына келтіру|Сбросить двухэтапную проверку
Recovery code|Қалпына келтіру коды|Резервный код
Set up two-step verification|Екі сатылы тексеруді баптау|Настройка двухэтапной проверки
Confirm password|Құпиясөзді растаңыз|Подтвердите пароль
Start setup|Баптауды бастау|Начать настройку
Enter this key in your authenticator app. It expires in five minutes.|Кілтті аутентификаторға бес минут ішінде енгізіңіз.|Введите ключ в приложении для аутентификации в течение пяти минут.
Verify|Растау|Подтвердить
Save your recovery code privately. Sign in again with the next authenticator code.|Қалпына келтіру кодын қауіпсіз жерде сақтаңыз. Келесі кодпен қайта кіріңіз.|Сохраните резервный код в надёжном месте. Войдите снова со следующим кодом из приложения.
Continue|Жалғастыру|Продолжить
Records|Жазбалар|Записи
Team|Команда|Команда
Activity|Әрекеттер|Журнал
Security|Қауіпсіздік|Безопасность
Refresh|Жаңарту|Обновить
Search records|Жазбаларды іздеу|Поиск по записям
Search|Іздеу|Найти
Filter and sort|Сүзу және сұрыптау|Фильтр и сортировка
Field|Өріс|Поле
All fields|Барлық өрістер|Все поля
Exact value|Нақты мән|Точное значение
Sort by|Сұрыптау өрісі|Сортировать по
Order|Реті|Порядок
Ascending|Өсу ретімен|По возрастанию
Descending|Кему ретімен|По убыванию
Apply|Қолдану|Применить
Clear|Тазалау|Сбросить
Previous|Алдыңғы|Назад
Next|Келесі|Далее
Page|Бет|Страница
New record|Жаңа жазба|Новая запись
Create record|Жазба қосу|Создать запись
Delete|Жою|Удалить
All roles can read. Editors can create and edit. Only owners manage access.|Барлық рөлдер жазбаларды оқи алады. Редакторлар жазба қосып, өзгерте алады. Рұқсатты тек иесі басқарады.|Читать могут все. Редакторы могут добавлять и менять записи. Только владелец управляет доступом.
Related records|Байланысты жазбалар|Связанные записи
Save links separately. Enter up to 100 IDs separated by commas. Clear the field to remove all links.|Байланыстарды бөлек сақтаңыз. Үтірмен бөліп, 100-ге дейін ID енгізіңіз. Барлық байланысты жою үшін өрісті тазалаңыз.|Связи сохраняются отдельно. Укажите до 100 ID через запятую. Чтобы убрать все связи, очистите поле.
Save links|Байланыстарды сақтау|Сохранить связи
Remove all links?|Барлық байланысты жою керек пе?|Убрать все связи?
Enter up to 100 distinct positive IDs.|100-ге дейін қайталанбайтын оң ID енгізіңіз.|Введите до 100 разных положительных ID.
Import and export|Импорт және экспорт|Импорт и экспорт
Export this page without IDs or links. Import creates new records from a JSON array, up to 100 rows and 64 KiB. A failed batch saves nothing.|Осы бет ID және байланыстарсыз экспортталады. Импорт JSON массивінен жаңа жазбалар жасайды. Шегі 100 жол және 64 КиБ. Қате болса, ештеңе сақталмайды.|Экспорт текущей страницы без ID и связей. Импорт создаёт новые записи из массива JSON до 100 строк и 64 КиБ. При ошибке весь импорт отменяется.
Export page|Бетті экспорттау|Экспорт страницы
Import JSON|JSON импорттау|Импорт JSON
Import cancelled. Check row|Импорт тоқтатылды. Жолды тексеріңіз|Импорт отменён. Проверьте строку
Someone changed this record. Copy your edits, then refresh.|Жазба өзгерді. Өзгерістеріңізді көшіріп, бетті жаңартыңыз.|Запись уже изменилась. Скопируйте свои правки и обновите список.
Too much data for this operation. Narrow the selection.|Деректер тым көп. Таңдауды азайтыңыз.|Слишком много данных. Уменьшите выборку.
Expected a JSON array of 1–100 records.|1–100 жазбадан тұратын JSON массиві қажет.|Нужен массив JSON от 1 до 100 записей.
Create records from file?|Файлдан жазбалар жасалсын ба?|Создать записи из файла?
Imported records|Импортталған жазбалар|Записей добавлено
Create role|Рөл жасау|Создать роль
Roles are reusable. To change permissions, create a new role and reassign members.|Рөлдерді қайта пайдалануға болады. Рұқсаттарды өзгерту үшін жаңа рөл жасап, оны қатысушыларға тағайындаңыз.|Роль можно назначать многим участникам. Чтобы изменить права, создайте новую роль и переназначьте участников.
Role name|Рөл атауы|Название роли
Start with a lowercase Latin letter. Use lowercase letters and digits only.|Кіші латын әрпінен бастаңыз. Тек кіші латын әріптері мен сандарды пайдаланыңыз.|Начните со строчной латинской буквы. Допустимы только строчные латинские буквы и цифры.
Create and edit|Қосу және өзгерту|Создание и изменение
Delete records|Жазбаларды жою|Удаление записей
See activity|Әрекеттерді көру|Просмотр журнала
Choose at least one permission.|Кемінде бір рұқсатты таңдаңыз.|Выберите хотя бы одно право.
Overview|Шолу|Сводка
Total records|Барлық жазба|Всего записей
Created · 24 h|Қосылды · 24 сағ|Создано за сутки
Edited · 24 h|Өзгертілді · 24 сағ|Изменено за сутки
Deleted · 24 h|Жойылды · 24 сағ|Удалено за сутки
Show more|Тағы көрсету|Показать ещё
Create account|Тіркелгі жасау|Создать аккаунт
3–64 lowercase Latin letters, numbers or . _ - . Start with a letter or number.|3–64 таңба. Латынның кіші әріптері, сандар, нүкте, астын сызу және дефис. Әріптен не саннан бастаңыз.|От 3 до 64 символов. Строчные латинские буквы, цифры, точка, подчёркивание и дефис. Начните с буквы или цифры.
At least 15 characters. Share privately and ask the user to change it.|Кемінде 15 таңба. Құпия түрде беріп, пайдаланушыдан өзгертуді сұраңыз.|От 15 символов. Передайте пароль лично и попросите его сменить.
Role|Рөл|Роль
Viewer|Көруші|Наблюдатель
Editor|Редактор|Редактор
Owner|Иесі|Владелец
Recent activity|Соңғы әрекеттер|Последние действия
Last 50 changes to records and access.|Жазбалар мен рұқсаттарға енгізілген соңғы 50 өзгеріс.|Последние 50 изменений записей и прав доступа.
Change password|Құпиясөзді өзгерту|Сменить пароль
Current password|Қазіргі құпиясөз|Текущий пароль
New password|Жаңа құпиясөз|Новый пароль
At least 15 characters.|Кемінде 15 таңба.|От 15 символов.
New authenticator code|Аутентификатордың жаңа коды|Новый код из приложения
Change password and sign out|Құпиясөзді өзгерту және шығу|Сменить пароль и выйти
Disabled|Бұғатталған|Заблокирован
Setup pending|Баптау қажет|Ожидает настройки
Save|Сақтау|Сохранить
Enable|Қосу|Включить
Disable|Бұғаттау|Заблокировать
Change access and end active sessions?|Рұқсаттарды өзгертіп, сеанстарды аяқтау керек пе?|Изменить доступ и завершить активные сеансы?
Changes saved|Өзгерістер сақталды|Изменения сохранены
Record created|Жазба қосылды|Запись создана
Record deleted|Жазба жойылды|Запись удалена
Account created|Тіркелгі жасалды|Аккаунт создан
Check the value|Мәнді тексеріңіз|Проверьте значение
Record|Жазба|Запись
Edit|Өзгерту|Изменить
Save changes|Өзгерістерді сақтау|Сохранить изменения
Delete record|Жазбаны жою|Удалить запись
This cannot be undone.|Бұл әрекетті кері қайтару мүмкін емес.|Это действие нельзя отменить.
No matches. Clear the filters and try again.|Ештеңе табылмады. Сүзгілерді тазалап, қайталаңыз.|Ничего не найдено. Сбросьте фильтры и повторите поиск.
UUID, e.g. 3f90c931-64ab-4653-8564-91273aadbf13|UUID, мысалы 3f90c931-64ab-4653-8564-91273aadbf13|UUID, например 3f90c931-64ab-4653-8564-91273aadbf13
JSON, e.g. {"active":true}|JSON, мысалы {"active":true}|JSON, например {"active":true}
JSON array, e.g. ["tea","coffee"]|JSON массиві, мысалы ["tea","coffee"]|Массив JSON, например ["tea","coffee"]
JSON array, e.g. [1,2]|JSON массиві, мысалы [1,2]|Массив JSON, например [1,2]
JSON array, e.g. [true,false]|JSON массиві, мысалы [true,false]|Массив JSON, например [true,false]
No records yet.|Жазбалар жоқ.|Записей нет.
No records yet. Use the form to add the first one.|Алғашқы жазбаны форма арқылы қосыңыз.|Добавьте первую запись через форму.
No value|Мәні жоқ|Без значения
Choose a value|Мәнді таңдаңыз|Выберите значение
(optional)| (міндетті емес)|(необязательно)
Positive ID from|Оң идентификатор, кесте|Положительный ID из таблицы
Enter a positive record ID.|Оң идентификатор енгізіңіз.|Введите положительный ID записи.
Whole number|Бүтін сан|Целое число
Whole minor units, e.g. 1250 for 12.50|Ең кіші ақша бірлігімен, мысалы 12.50 үшін 1250|В минимальных единицах валюты, например 1250 для 12,50
Exact decimal, e.g. 12.50|Ондық сан, мысалы 12.50|Десятичное число, например 12.50
Include your time zone, e.g. 2026-01-01T14:30:00Z|Уақыт белдеуін көрсетіңіз, мысалы 2026-01-01T14:30:00Z|Укажите часовой пояс, например 2026-01-01T14:30:00Z
Calendar date|Күнтізбелік күн|Календарная дата
Enter a new authenticator code.|Аутентификатордың жаңа кодын енгізіңіз.|Введите свежий код из приложения.
Check the field types and formats.|Өріс түрлері мен пішімдерін тексеріңіз.|Проверьте типы и форматы полей.
Check your credentials and use a fresh code.|Логин мен құпиясөзді тексеріп, жаңа кодты қолданыңыз.|Проверьте логин и пароль, используйте свежий код.
Your role cannot perform this action.|Бұл әрекетке рұқсат жоқ.|Недостаточно прав для этого действия.
Record no longer available. Refresh the list.|Жазба жоқ. Тізімді жаңартыңыз.|Запись недоступна. Обновите список.
These values are already in use.|Бұл мәндер қолданыста.|Эти значения уже используются.
Check the username and password requirements.|Пайдаланушы аты мен құпиясөз талаптарын тексеріңіз.|Проверьте требования к имени и паролю.
Too many attempts. Wait one minute.|Тым көп әрекет. Бір минут күтіңіз.|Слишком много попыток. Подождите минуту.
Request failed. Check your values and refresh before retrying.|Қате шықты. Мәндерді тексеріп, бетті жаңартыңыз.|Запрос не выполнен. Проверьте значения и обновите страницу.
Reduce the record size to 64 KiB or less.|Жазбаны 64 КиБ дейін азайтыңыз.|Уменьшите запись до 64 КиБ.
Connection lost. Refresh before retrying.|Байланыс үзілді. Бетті жаңартыңыз.|Связь потеряна. Обновите страницу перед повтором.
`;

const grants={write:'Create and edit',delete:'Delete records',audit:'See activity',import:'Import JSON',export:'Export page'};
async function profiles() {
  const items=await request('/profiles');
  const select=el('newRole'), previous=select.value;
  select.length=2;
  el('definitions').replaceChildren();
  for (const item of items) {
    select.add(new Option(item.name,item.name));
    const desc=document.createElement('p'), name=document.createElement('b');
    name.textContent=item.name;
    desc.append(name,' · ',item.grants.map(g=>t(grants[g])).join(', '));
    el('definitions').append(desc);
  }
  select.value=previous;
}

function showLinks(row) {
  const root=el('linkForms');
  root.replaceChildren();
  el('links').hidden=!row || !model.links?.length;
  if (el('links').hidden) return;
  for (const f of model.links) {
    const form=document.createElement('form'), text=document.createElement('label');
    const field=document.createElement('textarea'), save=document.createElement('button');
    field.id='link-'+f.name;
    text.htmlFor=field.id;
    text.textContent=label(f.name)+' · '+f.target;
    save.textContent=t('Save links');
    save.hidden=!model.permissions.includes('write');
    field.disabled=save.disabled=true;
    form.append(text,field,save);
    root.append(form);
    const path='/links/'+row.id+'?field='+encodeURIComponent(f.name);
    request(path).then(ids=>{
      field.value=ids.join(', ');
      field.disabled=save.hidden;
      save.disabled=false;
      form.onsubmit=e=>{
        e.preventDefault();
        const next=field.value.trim()?field.value.split(',').map(s=>s.trim()):[];
        if (next.some(id=>!/^[1-9][0-9]{0,18}$/.test(id)) || next.length>100 || new Set(next).size!==next.length) {
          notice(t('Enter up to 100 distinct positive IDs.'),true);
          return;
        }
        if (!next.length && ids.length && !confirm(t('Remove all links?'))) return;
        run(async()=>{
          await request(path,'PUT',JSON.stringify({before:ids,ids:next}),row._version);
          ids=next.sort((a,b)=>a.length-b.length || (a<b?-1:1));
          field.value=ids.join(', ');
          notice(t('Changes saved'));
        });
      };
    }).catch(e=>{if (form.isConnected) notice(e.message,true);});
  }
}

function initTools() {
  for (const [id,title] of Object.entries(grants)) {
    const box=document.createElement('input'), name=document.createElement('label');
    box.type='checkbox';
    box.name='grant';
    box.value=id;
    name.append(box,t(title));
    el('permissions').append(name);
  }
  const write=el('permissions').querySelector('[value=write]');
  el('permissions').onchange=()=>{
    const required=el('permissions').querySelector('[value=import]:checked,[value=delete]:checked');
    if (required) write.checked=true;
    write.disabled=!!required;
  };
  bind('profile',async()=>{
    const selected=[...el('permissions').querySelectorAll(':checked')].map(node=>node.value);
    if (!selected.length) throw Error(t('Choose at least one permission.'));
    await send('/profiles',{name:input('roleName'),grants:selected});
    el('profile').reset();
    write.disabled=false;
    await profiles();
    notice(t('Changes saved'));
  });
  el('upload').onclick=()=>el('file').click();
  el('file').onchange=()=>{
    const file=el('file').files[0];
    el('file').value='';
    if (!file) return;
    run(async()=>{
      if (file.size>65536) throw Error(t('Reduce the record size to 64 KiB or less.'));
      const body=await file.text();
      let rows;
      try { rows=JSON.parse(body); } catch {}
      if (!Array.isArray(rows)||!rows.length||rows.length>100) throw Error(t('Expected a JSON array of 1–100 records.'));
      if (!confirm(t('Create records from file?')+' ('+rows.length+')')) return;
      const result=await request('/import','POST',body);
      await refresh();
      notice(t('Imported records')+' · '+result.created);
    });
  };
  el('download').onclick=()=>run(async()=>{
    const res=await fetch(recordPath(cursors.length-1).replace('/records','/export'),{redirect:'error'});
    if (!res.ok) throw panelError(res.status,{},'/export');
    const link=document.createElement('a');
    link.href=URL.createObjectURL(await res.blob());
    link.download=[model.workspace,model.name,cursors.length].filter(Boolean).join('-')+'.json';
    link.click();
    setTimeout(()=>URL.revokeObjectURL(link.href),10000);
  });
}
