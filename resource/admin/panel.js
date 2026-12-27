'use strict';
const language = localStorage.getItem('admin-language') || 'en';
const words = new Map();
function translate(text) {
  return words.get(text) || text;
}
function panelError(status,problem,path) {
  if (problem.error==='invalid_assignment') return Error(t('Check the manager, reporting chain and expiry time.'));
  if (problem.error==='section_denied') return Error(t('No access to this section. Ask the owner for access.'));
  if (problem.error==='duplicate_customer') return Error(t('This customer name is already taken.'));
  if (model?.workflow?.customerField && path.startsWith('/records')) {
    if (status===409 && problem.error==='conflict') return Error(t('Check for a duplicate reference or an unknown customer ID.'));
    if (status===422 && !problem.fields) return Error(t('Use an uppercase reference and positive amounts. Check the weight.'));
  }
  if (problem.error==='validation_failed' && !problem.fields) return Error(t('Check the record values and constraints.'));
  if (problem.error==='job_conflict') return Error(t('Job already queued or changed. Refresh the list.'));
  if (problem.error==='workflow_conflict') return Error(t('This action is blocked. Refresh and check the status and open requests.'));
  if (problem.error==='owner_required') return Error(t('A different owner must decide.'));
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
        if (field===model.workflow?.customerField) {
          const customers=await request('/customers?q='+q);
          if (node.value===q) list.replaceChildren(...customers.slice(0,20).map(c=>new Option(c.name,c.id)));
          return;
        }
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
  try {
    model=await request('/model');
  } catch (error) {
    if ([400,403].includes(error.status) && new URLSearchParams(location.search).has('model')) {
      location.replace('/');
      return;
    }
    throw error;
  }
  document.querySelector('[data-page=jobs]').hidden=!model.jobs;
  el('title').textContent=t(label(model.name));
  el('company').textContent=model.workspace;
  el('company').hidden=!model.workspace;
  el('download').hidden=!model.permissions.includes('export');
  el('upload').hidden=!model.permissions.includes('import');
  el('transfer').hidden=el('download').hidden && el('upload').hidden;
  el('role').textContent=model.username+' · '+t(label(model.role));
  document.querySelector('[data-page=team]').hidden=!model.permissions.includes('team');
  document.querySelector('[data-page=history]').hidden=!model.permissions.includes('audit');
  for (const f of ['id',...model.fields.map(f=>f.name)]) {
    for (const id of ['filter','sort']) el(id).add(new Option(t(label(f)),f));
  }
  if (model.workflow?.customerField) {
    document.querySelector('[data-page=customers]').hidden=false;
    el('customerForm').hidden=!model.permissions.includes('team');
  }
  if (model.suite) setupSuite();
  if (model.suite?.restricted) document.querySelector('[data-page=reports]').hidden=true;
  else setupReports();
  buildFields();
  el('workspace').hidden=false;
  await refresh();
  if (model.workflow && model.permissions.includes('write')) {
    document.querySelector('[data-page=inbox]').hidden=false;
    el('reloadInbox').onclick=()=>run(loadInbox);
    await loadInbox();
  }
}
const input = id => el(id).value;
function memberRow(m) {
  const row=document.createElement('form'), user=document.createElement('b'), badge=document.createElement('small');
  row.className='row';
  user.textContent=m.username;
  if (model.suite && m.role!=='owner') {
    const details=document.createElement('div');
    details.className='hint staff-caption';
    details.textContent=[m.directoryActive!=null && t(m.directoryActive?'Managed by directory':'Disabled by directory'), m.department, m.manager && '↑ '+m.manager,
      t(m.limited?'Selected sections only':'Full role across all sections')].filter(Boolean).join(' · ');
    user.append(details);
  }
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
  if (m.directoryActive!=null) {
    role.disabled=true;
    status.disabled=!m.directoryActive;
    row.append(role,status);
  } else {
    row.append(role,save,status);
  }
  if (model.suite) {
    const access=document.createElement('button');
    access.type='button';
    access.textContent=t('Access');
    access.onclick=()=>run(()=>editAccess(m.username));
    row.append(access);
  }
  if (!m.disabled) {
    const end=document.createElement('button');
    end.type='button';
    end.textContent=t('End sessions');
    end.title=t('Sign out on every device without changing access.');
    end.setAttribute('aria-label',end.textContent+' · '+m.username);
    end.onclick=()=>{
      if (!confirm(t('End sessions')+' · '+[model.workspace,m.username].filter(Boolean).join(' / ')+'?\n'+end.title)) return;
      run(async()=>{
        await send('/team/signout',{username:m.username},'POST');
        notice(t('Sessions ended'));
      });
    };
    row.append(end);
  }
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
  el('access').hidden=true;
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
  const actions={provision:'Create account',sync:'Directory sync',signout:'Sessions ended',restrict:'Access limited',unrestrict:'Role access restored',revoke:'Access revoked',delegate:'Temporary access granted',customer_create:'Customer created',customer_rename:'Customer renamed',request:'Approval requested',move:'Status changed',approve:'Approved',reject:'Rejected',restore:'Restored',profile:'Create role',links:'Related records',POST:'Record created',PUT:'Changes saved',DELETE:'Record deleted',owner:'Owner',invite:'Create account',role:'Role',enable:'Enable',disable:'Disable'};
  const teamEvents = new Set(['provision','sync','signout','restrict','unrestrict','revoke','delegate','owner','invite','role','enable','disable','profile']);
  for (const event of events) {
    const row=document.createElement('div');
    row.className='row';
    const [verb,role]=event.Action.split('.');
    const action=t(actions[verb] || verb)+(role?' · '+t(label(role)):'');
    const section = teamEvents.has(verb) ? t('Team') : t(label(event.Model));
    for (const text of [new Date(event.At).toLocaleString(language),event.Actor,...(model.suite?[section]:[]),action,event.Target]) {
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
  initCustomers();
  el('reloadJobs').onclick=()=>run(loadJobs);
  el('jobState').onchange=()=>run(loadJobs);
  bind('addJob',queueJob);
  el('addJob').oninput=()=>{submissionKey=null;};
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
  el('sso').onclick=()=>run(async()=>{
    const provider=await send('/auth/oidc/start',{});
    location.assign(provider.url);
  });
  el('cancelSSO').onclick=()=>run(async()=>{
    await send('/auth/oidc/cancel',{});
    location.replace('/');
  });
  bind('corporate',async()=>{
    try {
      await send('/auth/oidc/finish',{code:input('corporateCode')});
    } catch (error) {
      el('login').hidden=false;
      el('sso').focus();
      if (error.status===401) throw Error(t('Verification failed. Start sign-in again.'));
      throw error;
    } finally {
      el('corporate').hidden=true;
      el('corporate').reset();
    }
    await openWorkspace();
  });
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
    await send('/team',{username:input('newUser'),password:input('newPassword'),role:input('newRole'),fullRole:model.suite?el('fullRole').checked:undefined});
    el('invite').reset();
    await members();
    notice(t('Account created'));
  });
  el('more').onclick=()=>run(()=>members(true));
  el('filter').onchange=()=>{el('equals').disabled=!input('filter');};
  bind('filters',async()=>{
    if (model.suite) history.replaceState(null, '', sectionLink(model.name).href);
    query=new URLSearchParams({q:input('search'),field:input('filter'),value:input('filter')?input('equals'):'',sort:input('sort'),dir:input('direction')});
    cursors=['0'];
    await refresh();
  });
  el('filters').onreset=()=>{el('equals').disabled=true;setTimeout(()=>el('filters').requestSubmit(),0);};
  const tabs=document.querySelectorAll('[data-page]');
  for (const tab of tabs) tab.onclick=()=>run(async()=>{
    const id=tab.dataset.page;
    if (id==='customers') await loadCustomers();
    if (id==='jobs') await loadJobs();
    if (id==='inbox') await loadInbox();
    if (id==='reports') await runReport();
    if (id==='team') await members();
    if (id==='overview') await overview();
    if (id==='history') await activity();
    showPage(id);
  });
  // Restore a valid secure session without storing credentials in JavaScript.
  run(async()=>{
    const response=await fetch('/auth/me',{redirect:'error'});
    const step=location.hash;
    if (step==='#sso-mfa'||step==='#sso-failed') history.replaceState(null,'','/');
    if (response.ok) await openWorkspace();
    else if (response.status!==401) throw panelError(response.status,{},'/auth/me');
    else if (response.headers.get('X-Shanraq-SSO')==='1') {
      el('sso').hidden=false;
      if (step==='#sso-mfa') {
        el('login').hidden=true;
        el('corporate').hidden=false;
        el('corporateCode').focus();
      } else if (step==='#sso-failed') {
        notice(t('Sign-in failed. Try again or ask your administrator to check your account and authenticator.'),true);
      }
    }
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
  for (const node of document.querySelectorAll('label, h1, h2, button, span, option, p, summary, th, .hint')) {
    if (!node.childElementCount) node.textContent=t(node.textContent);
  }
  for (const attr of ['placeholder','aria-label']) {
    for (const node of document.querySelectorAll('['+attr+']')) node.setAttribute(attr,t(node.getAttribute(attr)));
  }
}
const translations=`
Check for a duplicate reference or an unknown customer ID.|Тапсырыс нөмірі қайталануы немесе клиент ID қате болуы мүмкін.|Проверьте, не занят ли номер заказа и существует ли клиент с таким ID.
Use an uppercase reference and positive amounts. Check the weight.|Нөмірді бас әріппен жазыңыз. Сома мен салмақ оң болуы керек.|Проверьте номер заказа, сумму и вес. Используйте заглавные буквы и положительные значения.
Orders|Тапсырыстар|Заказы
Contacts|Байланыстар|Контакты
Company id|Компания ID|ID компании
Reference|Тапсырыс нөмірі|Номер заказа
Customer id|Клиент ID|ID клиента
Status|Күйі|Статус
Placed at|Тапсырыс уақыты|Дата заказа
Usd cents|АҚШ центі|Центы США
Weight kg|Салмақ, кг|Вес, кг
Draft|Жоба|Черновик
Paid|Төленді|Оплачен
Pending|Күтуде|Ожидает
Shipped|Жіберілді|Отправлен
Cancelled|Бас тартылды|Отменён
Customer created|Клиент қосылды|Клиент добавлен
Customer renamed|Клиент атауы өзгертілді|Имя клиента изменено
Choose an ID from Customers.|Клиенттер бөлімінен ID таңдаңыз.|Выберите ID в разделе «Клиенты».
Use a unique ID. You cannot change it after saving.|Бірегей нөмірді қолданыңыз. Сақтағаннан кейін оны өзгертуге болмайды.|Укажите уникальный номер. После сохранения изменить его нельзя.
Cancel|Бас тарту|Отмена
Customers|Клиенттер|Клиенты
Customer name or ID|Клиенттің аты немесе ID|Имя или ID клиента
New customer|Жаңа клиент|Новый клиент
Customer name|Клиенттің аты|Имя клиента
Use a unique display name, up to 100 characters. Renaming keeps the same ID.|100 таңбаға дейінгі бірегей атауды енгізіңіз. Атауды өзгерткенде ID сақталады.|Укажите уникальное имя до 100 символов. При переименовании ID сохранится.
No customers found.|Клиенттер табылмады.|Клиенты не найдены.
Show orders|Тапсырыстарды көру|Показать заказы
Rename|Атауын өзгерту|Переименовать
Customer saved|Клиент сақталды|Клиент сохранён
This customer name is already taken.|Бұл атау қолданыста.|Клиент с таким именем уже есть.
Check the record values and constraints.|Мәндер мен шектеулерді тексеріңіз.|Проверьте значения и ограничения полей.
Unread decisions|Оқылмаған шешімдер|Непрочитанные решения
Mark as read|Оқылды деп белгілеу|Отметить прочитанным
Discard unsaved changes?|Сақталмаған өзгерістер жойылсын ба?|Отменить несохранённые изменения?
Jobs|Тапсырмалар|Задачи
Job history|Тапсырмалар тарихы|История задач
Show up to 30 recent jobs|Соңғы 30 тапсырманы көрсету|Показать до 30 последних задач
All states|Барлық күйлер|Все статусы
Queued|Кезекте|В очереди
Running|Орындалуда|Выполняется
Completed|Аяқталды|Завершено
Failed|Қате|Ошибка
One-time job|Бір реттік тапсырма|Разовый запуск
Task|Тапсырма|Задача
Delay in minutes|Кідіріс (минут)|Задержка в минутах
Use 0 for the next worker poll or delay up to 30 days. Recurring schedules stay unchanged.|Келесі тексерісте іске қосу үшін 0 енгізіңіз. Ең ұзақ кідіріс 30 күн. Кесте өзгермейді.|Укажите 0 для запуска при следующей проверке очереди. Максимум 30 дней. Расписание не изменится.
Queue job|Кезекке қосу|Добавить в очередь
Jobs wait until a worker is online. Refresh to see progress.|Тапсырмалар орындаушы қосылғанша күтеді. Күйін көру үшін тізімді жаңартыңыз.|Для запуска нужен работающий обработчик. Обновите список, чтобы увидеть результат.
Pending orders|Күтілудегі тапсырыстар|Ожидающие заказы
Manual only|Тек қолмен|Только вручную
Interval (minutes)|Аралық (минут)|Интервал в минутах
Attempts|Әрекеттер|Попытки
Available from|Орындалу уақыты|Доступна с
Lease until|Орындалу мерзімі|Зарезервирована до
Finished|Аяқталу уақыты|Завершена
Retry once|Бір рет қайталау|Повторить один раз
Job already queued or changed. Refresh the list.|Тапсырма кезекте немесе өзгерген. Тізімді жаңартыңыз.|Задача уже в очереди или изменилась. Обновите список.
No matching jobs.|Тапсырма табылмады.|Задач с таким статусом нет.
Job queued.|Тапсырма кезекке қосылды.|Задача добавлена в очередь.
Approval rules|Мақұлдау ережелері|Правила согласования
Backup reviewer|Қосалқы келісуші|Заместитель
Assigned reviewer|Тағайындалған келісуші|Назначенный согласующий
Backup deadline|Алмастыру мерзімі|Срок замещения
Ready for your decision|Сіздің шешіміңізді күтуде|Ждут вашего решения
Show all requests|Барлық өтінімдерді көрсету|Показать все заявки
Review step|Мақұлдау кезеңі|Этап согласования
Due|Мерзімі|Срок
Overdue · any eligible owner|Мерзімі өтті · өкілетті иелерге ашық|Срок истёк · доступно другим владельцам
Any eligible owner|Өкілетті иелердің бірі|Любой доступный владелец
Direct transition|Тікелей өту|Без согласования
Order webhook|Тапсырыс вебхугы|Вебхук заказа
min|мин|мин
Approvals|Мақұлдау|Согласования
Workflow|Жұмыс барысы|Ход работы
Awaiting approval|Мақұлдауды күтуде|Ожидают решения
Showing up to 20 open requests. Your own requests appear last and need another owner’s decision.|20 өтінімге дейін көрсетіледі. Сіздің өтінімдеріңіз соңында. Шешімді басқа иесі қабылдайды.|До 20 заявок, ваши идут последними. Решение принимает другой владелец.
Recent decisions|Соңғы шешімдер|Последние решения
Last 20 decisions. Refresh to check for updates.|Соңғы 20 шешім. Жаңалықтарды көру үшін тізімді жаңартыңыз.|Показаны последние 20 решений. Обновите список, чтобы увидеть новые.
No open requests.|Ашық өтінімдер жоқ.|Нет открытых заявок.
No decisions yet.|Шешімдер әлі жоқ.|Решений пока нет.
Approval requested|Мақұлдауға жіберілді|Отправлено на согласование
Status changed|Күйі өзгертілді|Статус изменён
Approved|Мақұлданды|Одобрено
Rejected|Қабылданбады|Отклонено
Restored|Қалпына келтірілді|Восстановлено
Review|Тексеру|Рассмотреть
Approve|Мақұлдау|Одобрить
Reject|Қабылдамау|Отклонить
Restore|Қалпына келтіру|Восстановить
Previous values|Алдыңғы мәндер|Предыдущие значения
Request approval|Мақұлдауға жіберу|Запросить согласование
Change status|Күйді өзгерту|Изменить статус
A different owner must decide.|Шешімді басқа иесі қабылдайды.|Решение принимает другой владелец.
This action is blocked. Refresh and check the status and open requests.|Әрекет бұғатталған. Тізімді жаңартып, күй мен өтінімдерді тексеріңіз.|Действие недоступно. Обновите список, проверьте статус и открытые заявки.
Save your changes before continuing.|Алдымен өзгерістерді сақтаңыз.|Сначала сохраните изменения.
No further transitions.|Басқа ауысулар жоқ.|Это конечный статус.
Choose the next status.|Келесі күйді таңдаңыз.|Выберите следующий статус.
Language|Тіл|Язык
Theme|Тақырып|Тема
Sign in|Кіру|Войти
Sign in with your organization|Ұйым арқылы кіру|Войти через организацию
Verify your sign-in|Кіруді растаңыз|Подтвердите вход
Enter the code from your Shanraq authenticator.|Shanraq үшін растау қолданбасындағы кодты енгізіңіз.|Введите код для Shanraq из приложения-аутентификатора.
Verification failed. Start sign-in again.|Растау сәтсіз аяқталды. Қайта кіріңіз.|Проверка не пройдена. Начните вход заново.
Sign-in failed. Try again or ask your administrator to check your account and authenticator.|Кіру мүмкін болмады. Қайталап көріңіз немесе әкімшіден тіркелгіңіз бен растау қолданбасын тексеруді сұраңыз.|Не удалось войти. Повторите попытку или попросите администратора проверить учётную запись и второй фактор.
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
Reports|Есептер|Отчёты
Report settings|Есеп параметрлері|Настройки отчёта
Reports include all pages. Change filters in Records.|Есепке барлық беттер кіреді. Сүзгілерді «Жазбалар» бөлімінде өзгертіңіз.|В отчёт входят все страницы. Фильтры можно изменить в разделе «Записи».
All records|Барлық жазбалар|Все записи
Group by|Топтау өрісі|Группировать по
No grouping|Топтаусыз|Без группировки
Month|Ай|Месяц
Sum of|Қосынды өрісі|Суммировать
Sum|Қосынды|Сумма
Count only|Тек саны|Только количество
Run report|Есеп құру|Сформировать отчёт
Summary|Қорытынды|Итоги
With a value|Мәні бар|С заполненным полем
Money uses minor units. Only add amounts in the same currency.|Сомалар ең кіші ақша бірлігімен көрсетіледі. Тек бір валютадағы сомаларды қосыңыз.|Суммы указаны в минимальных денежных единицах. Складывайте суммы только в одной валюте.
Yes|Иә|Да
No|Жоқ|Нет
The bars show the share of records in each group.|Жолақтар әр топтағы жазбалардың үлесін көрсетеді.|Полосы показывают долю записей в каждой группе.
Only the 20 most recent months are shown. Totals include all months.|Соңғы 20 ай ғана көрсетілген. Қорытындыға барлық айлар кіреді.|Показаны последние 20 месяцев. Итоги учитывают все месяцы.
Only the 20 largest groups are shown. Totals include all groups.|Ең үлкен 20 топ қана көрсетілген. Қорытындыға барлық топтар кіреді.|Показаны 20 крупнейших групп. Итоги учитывают все группы.
Run the report to see the results.|Нәтижені көру үшін есеп құрыңыз.|Сформируйте отчёт, чтобы увидеть результаты.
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
Workspace overview|Жұмыс кеңістігіне шолу|Общая сводка
Access|Қолжетімділік|Доступ
Department|Бөлімше|Подразделение
Manager username|Басшының логині|Логин руководителя
Use an active teammate’s username. Managers do not inherit permissions.|Белсенді қызметкердің логинін енгізіңіз. Басшыға құқықтар автоматты түрде берілмейді.|Укажите логин активного сотрудника. Руководитель не наследует права.
Access level|Қолжетімділік деңгейі|Уровень доступа
Selected sections only|Тек таңдалған бөлімдер|Только выбранные разделы
Full role across all sections|Барлық бөлімде рөлдің толық құқықтары|Все права роли во всех разделах
Leave all sections closed to block records. Restricted accounts cannot use reports, exports or workflows.|Жазбаларды жабу үшін барлық бөлімді өшіріңіз. Шектеулі режимде есептер, экспорт және жұмыс процестері қолжетімсіз.|Чтобы закрыть доступ к записям, снимите все отметки разделов. В ограниченном режиме недоступны отчёты, экспорт и рабочие процессы.
Edit requires a writing role, all fields and all records in a section without links or workflows.|Өңдеу үшін жазу құқығы, барлық өріс пен жазба қажет. Бөлімде байланыстар мен жұмыс процестері болмауы керек.|Для редактирования нужны права на запись и доступ ко всем полям и записям раздела без связей и рабочих процессов.
Save access|Рұқсатты сақтау|Сохранить доступ
Restore full role access?|Рөлдің толық құқықтарын қалпына келтіру керек пе?|Вернуть все права роли?
Record IDs|Жазба ID-лері|ID записей
Up to 100 IDs separated by commas. Leave blank for all records.|Үтір арқылы 100 ID-ге дейін. Барлық жазба үшін бос қалдырыңыз.|До 100 ID через запятую. Пустое поле открывает все записи.
Access until (UTC)|Рұқсат мерзімі (UTC)|Доступ до (UTC)
Optional. Choose a time within 90 days. Access then closes automatically.|Міндетті емес. 90 күн ішінде уақытты таңдаңыз. Содан кейін рұқсат тоқтайды.|Необязательно. Срок до 90 дней. Затем доступ закроется автоматически.
Select at least one field.|Кемінде бір өрісті таңдаңыз.|Выберите хотя бы одно поле.
Check record IDs and remove duplicates.|ID-лерді тексеріп, қайталанатындарын жойыңыз.|Проверьте ID записей и удалите дубликаты.
Check the expiry time in UTC.|Уақытты UTC бойынша тексеріңіз.|Проверьте срок доступа по UTC.
Check the manager, reporting chain and expiry time.|Басшыны, бағыныстылықты және мерзімді тексеріңіз.|Проверьте руководителя, иерархию и срок доступа.
No access to this section. Ask the owner for access.|Бөлім жабық. Иесінен рұқсат сұраңыз.|Раздел закрыт. Обратитесь за доступом к владельцу.
New accounts start with no sections. Choose Access to assign permissions.|Жаңа тіркелгіде бөлімдер жабық. Рұқсаттарды «Қолжетімділік» арқылы беріңіз.|Изначально все разделы закрыты. Назначьте права через «Доступ».
Managed by directory|Каталог арқылы басқарылады|Управляется каталогом
Disabled by directory|Каталогта өшірілген|Отключён в каталоге
Directory sync|Каталогты синхрондау|Синхронизация каталога
End sessions|Сеанстарды аяқтау|Завершить сеансы
Sessions ended|Сеанстар аяқталды|Сеансы завершены
Sign out on every device without changing access.|Кіру құқықтарын өзгертпей, барлық құрылғылардағы сеанстарды аяқтау.|Пользователь выйдет из аккаунта на всех устройствах. Права доступа сохранятся.
Access limited|Рұқсат шектелді|Доступ ограничен
Role access restored|Рөл құқықтары қайтарылды|Права роли восстановлены
Access revoked|Рұқсат қайтарылды|Доступ отозван
Temporary access granted|Уақытша рұқсат берілді|Выдан временный доступ
Current record counts and changes over the last 24 hours.|Қазіргі жазбалар саны және соңғы 24 сағаттағы өзгерістер.|Количество записей сейчас и изменения за последние сутки.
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
    text.textContent=(f.label || t(label(f.name)))+' · '+f.target;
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
    const res=await fetch(recordPath(cursors.length-1).replace('/records','/export'),{headers:modelHeaders(),redirect:'error'});
    if (!res.ok) throw panelError(res.status,{},'/export');
    const link=document.createElement('a');
    link.href=URL.createObjectURL(await res.blob());
    link.download=[model.workspace,model.name,cursors.length].filter(Boolean).join('-')+'.json';
    link.click();
    setTimeout(()=>URL.revokeObjectURL(link.href),10000);
  });
}

function setupReports() {
  const group=el('reportGroup'), sum=el('reportSum');
  for (const f of model.fields) {
    const title=t(label(f.name));
    if (['enum','bool'].includes(f.kind)) group.add(new Option(title,f.name));
    if (['date','datetime'].includes(f.kind)) {
      group.add(new Option(title+' · '+t('Month')+(f.kind==='datetime'?' (UTC)':''),f.name));
    }
    if (['int64','money','decimal'].includes(f.kind)) sum.add(new Option(title,f.name));
  }
  for (const select of [group,sum]) {
    select.disabled=select.length===1;
    if (select===group && !select.disabled) select.selectedIndex=1;
  }
  el('reportOptions').onchange=resetReport;
  bind('reportOptions',runReport);
}

function resetReport() {
  el('reportUnit').hidden=!model.fields.some(f=>f.name===input('reportSum') && f.kind==='money');
  el('reportTotals').replaceChildren();
  el('reportRows').replaceChildren();
  el('breakdown').hidden=true;
  el('reportNote').textContent=t('Run the report to see the results.');
}

async function runReport() {
  resetReport();
  const group=input('reportGroup'), sum=input('reportSum');
  const params=new URLSearchParams({group,sum});
  for (const key of ['field','value','q']) if (query.has(key)) params.set(key,query.get(key));
  const filters=[];
  if (params.get('q')) filters.push('“'+params.get('q')+'”');
  if (params.get('field')) filters.push(t(label(params.get('field')))+' = “'+params.get('value')+'”');
  el('reportScope').textContent=filters.join(' · ') || t('All records');
  const {total,groups,truncated}=await request('/report?'+params);
  const count=n=>BigInt(n).toLocaleString(document.documentElement.lang);
  const amount=n=>n===null?'—':n.includes('.')?n:count(n);
  const card=(title,value)=>{
    const box=document.createElement('div'), number=document.createElement('b');
    number.textContent=value;
    box.append(title,number);
    el('reportTotals').append(box);
  };
  card(t('Total records'),count(total.records));
  if (sum) {
    card(t('With a value'),count(total.values));
    card(t('Sum')+' · '+t(label(sum)),amount(total.sum));
  }
  const note=el('reportNote');
  note.textContent=total.records==='0'?t(filters.length?'No matches. Clear the filters and try again.':'No records yet.'):'';
  if (!groups.length) return;
  const kind=model.fields.find(f=>f.name===group).kind;
  el('groupTitle').textContent=el('reportGroup').selectedOptions[0].text;
  el('sumTitle').hidden=!sum;
  el('sumTitle').textContent=sum?t(label(sum)):'';
  for (const row of groups) {
    const tr=el('reportRows').insertRow(), name=document.createElement('th');
    name.scope='row';
    name.textContent=row.group===null?t('No value'):kind==='bool'?t(row.group==='true'?'Yes':'No'):row.group;
    const bar=document.createElement('progress');
    bar.setAttribute('aria-hidden','true');
    bar.max=Number(total.records);
    bar.value=Number(row.records);
    name.append(bar);
    tr.append(name);
    tr.insertCell().textContent=count(row.records);
    if (sum) tr.insertCell().textContent=amount(row.sum);
  }
  el('breakdown').hidden=false;
  note.textContent=t('The bars show the share of records in each group.');
  if (truncated) note.textContent+=' '+t(['date','datetime'].includes(kind)?
    'Only the 20 most recent months are shown. Totals include all months.':
    'Only the 20 largest groups are shown. Totals include all groups.');
}

// Use the saved version, never a half-edited form, to request a transition.
let dirtyRecord=false;
function configureWorkflow(row,readOnly) {
  dirtyRecord=false;
  el('editor').oninput=()=>{dirtyRecord=true;};
  const flow=model.workflow, field=controls.get(flow.field);
  if (!row) field.value=flow.initial;
  field.disabled=true;
  if (flow.reference && row) controls.get(flow.reference).disabled=true;
  el('remove').hidden=true;
  el('process').hidden=true;
  if (!readOnly && row && field.value!==flow.initial) freezeRecord();
}
function freezeRecord() {
  for (const node of controls.values()) node.disabled=true;
  el('save').hidden=true;
  el('heading').textContent=t('Record')+' #'+selected;
}
function flowButton(parent,text,task) {
  const button=document.createElement('button');
  button.type='button';
  button.textContent=text;
  button.onclick=()=>run(task);
  parent.append(button);
  return button;
}
function displayWorkflow(row,history) {
  const flow=model.workflow, current=controls.get(flow.field).value;
  const saved=Array.from(controls.values(),node=>node.value);
  const waiting=history.some(e=>e.outcome==='waiting');
  if (waiting) freezeRecord();
  el('process').hidden=false;
  el('timeline').replaceChildren();
  el('steps').replaceChildren();
  const rules=flow.rules.filter(rule=>rule.from===current);
  el('flowHint').textContent=t(waiting?'A different owner must decide.':rules.length?'Choose the next status.':'No further transitions.');
  const commit=async(cmd,title,result)=>{
    if (Array.from(controls.values()).some((node,index)=>node.value!==saved[index])) {
      throw Error(t('Save your changes before continuing.'));
    }
    if (!confirm(title+' · #'+row.id+'?')) return;
    await request('/workflow/'+row.id,'POST',JSON.stringify(cmd),row._version);
    await refresh();
    await loadInbox();
    notice(t(result));
  };
  if (!waiting) for (const rule of rules) {
    const text=t(rule.approval?'Request approval':'Change status')+' → '+t(label(rule.to));
    flowButton(el('steps'),text,()=>commit({action:'move',to:rule.to},text,rule.approval?'Approval requested':'Status changed'));
  }
  for (const item of history) {
    const container=eventLine(el('timeline'),item);
    if (waiting || current!==flow.initial || item.kind==='move' || !model.permissions.includes('team')) continue;
    inspectEvent(container,item,true,actions=>{
      flowButton(actions,t('Restore'),()=>commit({action:'restore',event:item.id},t('Restore')+' · '+dateOf(item),'Restored'));
    });
  }
}
const dateOf=item=>new Date(item.when).toLocaleString(language);
function eventLine(parent,item) {
  const box=document.createElement('article'), top=document.createElement('div');
  box.className='flowEvent';
  top.className='row';
  const main=document.createElement('strong'), meta=document.createElement('div');
  main.textContent='#'+item.record+' · '+(item.kind==='move' ? t(label(item.from))+' → '+t(label(item.to)) : t(item.kind==='edit'?'Changes saved':'Restored'));
  meta.className='hint';
  meta.textContent=[item.actor,item.reviewer,dateOf(item)].filter(Boolean).join(' · ');
  top.append(main);
  if (item.kind==='move') {
    const status=document.createElement('span');
    status.textContent=t(item.outcome==='waiting'?'Awaiting approval':item.outcome==='rejected'?'Rejected':item.reviewer?'Approved':'Status changed');
    top.append(status);
  }
  box.append(top,meta);
  if (item.stages?.length) {
    const path=document.createElement('ol');
    path.className='reviewPath';
    for (const step of item.stages) {
      const point=document.createElement('li');
      point.textContent=t('Review step')+' '+step.level+' · '+(step.reviewer || step.active || t(step.reserved?'Assigned reviewer':'Any eligible owner'));
      if (step.reviewer) point.textContent+=item.outcome==='rejected' && step===item.stages.at(-1)?' ✕':' ✓';
      else if (item.outcome==='waiting') {
        point.className='active';
        const deadline=document.createElement('div');
        const backup=step.escalated && step.reserved;
        const caption=backup?'Backup deadline':step.escalated?'Overdue · any eligible owner':'Due';
        deadline.textContent=t(caption)+' · '+new Date(backup?step.backupUntil:step.due).toLocaleString(language);
        point.append(deadline);
      }
      path.append(point);
    }
    box.append(path);
  }
  parent.append(box);
  return box;
}
function inspectEvent(box,item,restore,addActions) {
  const button=flowButton(box,t(restore?'Previous values':'Review'),async()=>{
    const result=await request('/snapshot/'+item.id);
    const data=document.createElement('dl'), actions=document.createElement('div');
    // Preserve exact large integer literals in the review.
    for (const field of model.fields) {
      const term=document.createElement('dt'), detail=document.createElement('dd');
      term.textContent=t(label(field.name));
      detail.textContent=value(field,result[field.name]) || '—';
      const pair=document.createElement('div');
      pair.append(term,detail);
      data.append(pair);
    }
    actions.className='row';
    addActions(actions);
    button.replaceWith(data,actions);
    data.tabIndex=-1;
    data.focus({preventScroll:true});
  });
}
function drawRules() {
  el('processMap').hidden=!model.permissions.includes('team');
  const rows=el('mapRows');
  rows.replaceChildren();
  for (const rule of model.workflow.rules) {
    const path=document.createElement('ol');
    path.className='reviewPath';
    const node=text=>{
      const point=document.createElement('li');
      point.textContent=text;
      path.append(point);
    };
    node(t(label(rule.from)));
    if (!rule.reviews?.length) node(t(rule.approval?'Any eligible owner':'Direct transition'));
    for (const step of rule.reviews || []) {
      let title=step.owner+' · '+step.minutes+' '+t('min');
      if (step.field) {
        const raw=step.atLeast || '0';
        const condition=step.field==='usd_cents' && Number.isSafeInteger(Number(raw))
          ? '≥ '+(Number(raw)/100).toLocaleString(language,{style:'currency',currency:'USD'})
          : t(label(step.field))+' ≥ '+BigInt(raw).toLocaleString(language);
        title+=' · '+condition;
      }
      if (step.backup) title+=' → '+t('Backup reviewer')+' · '+step.backup+' · '+step.backupMinutes+' '+t('min');
      node(title);
    }
    node(t(label(rule.to)));
    rows.append(path);
  }
}

async function loadInbox() {
  drawRules();
  const items=await request('/workflow');
  const waiting=items.filter(item=>item.outcome==='waiting').length;
  const unread=model.workflow.notify ? await request('/notices') : [];
  const count=waiting+unread.length;
  document.querySelector('[data-page=inbox]').textContent=t('Approvals')+(count?' · '+count+(waiting===20 || unread.length===20?'+':''):'');
  el('unread').hidden=!unread.length;
  el('notices').replaceChildren();
  for (const item of unread) {
    const box=eventLine(el('notices'),item);
    flowButton(box,t('Mark as read'),async()=>{
      await send('/notices/'+item.id,{});
      await loadInbox();
    });
  }
  el('requests').replaceChildren();
  el('decisions').replaceChildren();
  const mine=el('myReviews');
  const ready=items.filter(item=>item.eligible).length;
  mine.hidden=!ready;
  const filter=onlyMine=>{
    mine.setAttribute('aria-pressed',String(onlyMine));
    mine.textContent=onlyMine?t('Show all requests'):t('Ready for your decision')+' · '+ready;
    for (const row of el('requests').children) row.hidden=onlyMine && !row.hasAttribute('data-ready');
  };
  mine.onclick=()=>filter(mine.getAttribute('aria-pressed')!=='true');
  filter(false);
  if (!waiting) el('requests').textContent=t('No open requests.');
  const seen=new Set(unread.map(item=>item.id));
  const hasHistory=items.some(item=>item.outcome!=='waiting' && !seen.has(item.id));
  el('decisions').parentElement.hidden=!hasHistory && unread.length>0;
  if (!hasHistory) el('decisions').textContent=t('No decisions yet.');
  for (const item of items) {
    if (seen.has(item.id)) continue;
    const open=item.outcome==='waiting';
    const box=eventLine(el(open?'requests':'decisions'),item);
    if (!open || !item.eligible) continue;
    box.dataset.ready='';
    inspectEvent(box,item,false,actions=>{
      for (const action of ['approve','reject']) {
        const title=t(label(action));
        const button=flowButton(actions,title,async()=>{
          if (!confirm(title+' #'+item.record+' · '+t(label(item.from))+' → '+t(label(item.to))+'?')) return;
          await send('/workflow/'+item.record,{action,event:item.id});
          await loadInbox();
          if (!dirtyRecord) await refresh();
          notice(t(action==='approve'?'Approved':'Rejected'));
        });
        if (action==='approve') button.className='primary';
      }
    });
  }
}

// Reuse the submission ID if the server accepted a job but its reply was lost.
let submissionKey;
async function queueJob() {
  submissionKey??=crypto.randomUUID();
  await send('/jobs',{action:'enqueue',task:input('jobTask'),minutes:Number(input('jobDelay')),key:submissionKey});
  submissionKey=null;
  el('jobDelay').value='0';
  el('jobState').value='';
  await loadJobs();
  notice(t('Job queued.'));
}

async function loadJobs() {
  const {tasks,jobs}=await request('/jobs?state='+input('jobState'));
  const menu=el('jobTask'), previous=menu.value, rows=el('jobRows');
  menu.replaceChildren();
  for (const task of tasks) menu.add(new Option(t(label(task.name)),task.name));
  if (tasks.some(task=>task.name===previous)) menu.value=previous;
  el('addJob').hidden=!tasks.length;
  menu.onchange=()=>{
    if (!tasks.length) return;
    const task=tasks[menu.selectedIndex];
    const schedule=task.minutes?t('Interval (minutes)')+' · '+task.minutes:t('Manual only');
    el('jobSchedule').textContent=schedule+'   /   '+t('Attempts')+' · '+task.maxAttempts;
  };
  menu.onchange();
  rows.replaceChildren();
  if (!jobs.length) rows.textContent=t('No matching jobs.');
  const states={ready:'Queued',running:'Running',done:'Completed',failed:'Failed'};
  for (const job of jobs) {
    const item=document.createElement('article'), row=document.createElement('div');
    const name=document.createElement('b'), badge=document.createElement('span'), detail=document.createElement('p');
    item.className='flowEvent';
    row.className='row';
    name.textContent=t(label(job.task))+' #'+job.id;
    badge.textContent=t(states[job.state]);
    detail.className='hint';
    const when=job.finished?'Finished':job.state==='running'?'Lease until':'Available from';
    const time=new Date(job.finished||job.available).toLocaleString(document.documentElement.lang);
    detail.textContent=t(when)+' '+time+' · '+t('Attempts')+' '+job.attempts+'/'+job.maxAttempts;
    row.append(name,badge);
    item.append(row,detail);
    if (job.state==='failed' && job.attempts<100) {
      flowButton(item,t('Retry once'),async()=>{
        await send('/jobs',{action:'retry',task:job.task,id:job.id,attempt:job.attempts});
        el('jobState').value='';
        await loadJobs();
        notice(t('Job queued.'));
      });
    }
    rows.append(item);
  }
}

function showPage(id) {
  for (const tab of document.querySelectorAll('[data-page]')) {
    const current=id===tab.dataset.page;
    tab.setAttribute('aria-current',String(current));
    el(tab.dataset.page).hidden=!current;
  }
}

let editingCustomer, customerQuery='', customerPages=[''];
function initCustomers() {
  bind('customerSearch',async()=>{
    customerQuery=input('customerQuery').trim();
    await loadCustomers(['']);
  });
  el('customerBack').onclick=()=>run(()=>loadCustomers(customerPages.slice(0,-1)));
  el('customerForm').onreset=()=>{
    editingCustomer=null;
    el('customerHeading').textContent=t('New customer');
    el('cancelRename').hidden=true;
  };
  bind('customerForm',async()=>{
    const name=input('customerName').trim();
    const body=JSON.stringify({name});
    if (editingCustomer) {
      await request('/customers/'+editingCustomer.id,'PUT',body,editingCustomer.version);
    } else {
      await request('/customers','POST',body);
    }
    el('customerForm').reset();
    customerQuery=el('customerQuery').value=name;
    await loadCustomers(['']);
    notice(t('Customer saved'));
  });
}

async function loadCustomers(pages=customerPages) {
  const params=new URLSearchParams({q:customerQuery,after:pages.at(-1)});
  const rows=await request('/customers?'+params);
  customerPages=pages;
  const list=el('customerList');
  list.replaceChildren();
  if (!rows.length) list.textContent=t('No customers found.');
  el('customerPager').hidden=pages.length===1 && rows.length<=20;
  el('customerBack').disabled=pages.length===1;
  el('customerNext').disabled=rows.length<=20;
  el('customerNext').onclick=()=>run(()=>loadCustomers([...pages,rows[19].id]));
  for (const c of rows.slice(0,20)) {
    const box=document.createElement('article');
    box.className='row flowEvent';
    const name=document.createElement('strong');
    name.textContent='#'+c.id+' · '+c.name;
    box.append(name);
    flowButton(box,t('Show orders')+' · '+c.records,async()=>{
      if (dirtyRecord && !confirm(t('Discard unsaved changes?'))) return;
      const field=model.workflow.customerField;
      el('filter').value=field;
      el('equals').disabled=false;
      el('equals').value=c.id;
      el('search').value='';
      el('filters').querySelector('details').open=true;
      query=new URLSearchParams({field,value:c.id,sort:input('sort'),dir:input('direction')});
      cursors=['0'];
      await refresh();
      controls.get(field).value=c.id;
      showPage('data');
    });
    if (model.permissions.includes('team')) {
      flowButton(box,t('Rename'),async()=>{
        editingCustomer=c;
        el('customerName').value=c.name;
        el('customerHeading').textContent=t('Rename')+' #'+c.id;
        el('cancelRename').hidden=false;
        el('customerForm').scrollIntoView({block:'nearest'});
      });
    }
    list.append(box);
  }
}

// A navigation starts a fresh page so a stale editor cannot submit into a
// different model. Only the shared HTTP-only session survives the switch.
function modelHeaders() {
  const name = model ? (model.suite && model.name) : new URLSearchParams(location.search).get('model');
  return name ? {'X-Shanraq-Model': name} : {};
}

function sectionLink(name, field, id) {
  const link = document.createElement('a');
  const params = new URLSearchParams({model: name});
  if (field) {
    params.set('field', field);
    params.set('value', id);
  }
  link.href = '/?' + params;
  link.textContent = t(label(name)) + (field === 'id' ? ' #' + id : '');
  return link;
}

function setupSuite() {
  document.querySelector('main').classList.add('suite');
  el('sections').hidden = el('scope').hidden = el('fullChoice').hidden = false;
  el('baseRoles').hidden = true;
  el('project').textContent = label(model.suite.name.replaceAll('-', ' '));
  document.title = t(label(model.name)) + ' · ' + el('project').textContent;
  for (const name of model.suite.models) {
    const link = sectionLink(name);
    if (model.name === name) link.setAttribute('aria-current', 'page');
    el('models').append(link);
  }
  const params = new URLSearchParams(location.search);
  const field = params.get('field'), id = params.get('value');
  if ((field === 'id' || model.fields.some(f => f.name === field && f.target)) && /^[1-9]\d{0,18}$/.test(id)) {
    el('filter').closest('details').open = true;
    el('filter').value = field;
    el('equals').disabled = false;
    el('equals').value = id;
    query = new URLSearchParams({field, value: id});
  }
  document.querySelector('[data-page=overview]').hidden = !model.permissions.includes('audit');
  el('refreshOverview').onclick = () => run(overview);
}

function relatedRecords(row) {
  const box = el('related');
  box.replaceChildren();
  box.hidden = true;
  if (!row) return;
  const links = [];
  for (const f of model.fields) {
    if (!f.target) continue;
    const id = value(f, row[f.name]);
    if (id) links.push(sectionLink(f.target, 'id', id));
  }
  for (const ref of model.suite.incoming) {
    const link = sectionLink(ref.model, ref.field, row.id);
    link.textContent += ' · ' + t(label(ref.field));
    links.push(link);
  }
  if (!links.length) return;
  const heading = document.createElement('b');
  heading.textContent = t('Related records');
  box.append(heading, ...links);
  box.hidden = false;
}

async function overview() {
  const counts = await request('/overview');
  const totals = el('totals');
  totals.replaceChildren();
  const format = new Intl.NumberFormat(document.documentElement.lang);
  for (const name of model.suite.models) {
    const line = document.createElement('div');
    line.append(sectionLink(name));
    for (const [key, title] of [['total','Total records'], ['created','Created · 24 h'],
      ['updated','Edited · 24 h'], ['removed','Deleted · 24 h']]) {
      const cell = document.createElement('div'), count = document.createElement('b');
      count.textContent = format.format(counts[name][key]);
      cell.append(t(title), count);
      line.append(cell);
    }
    totals.append(line);
  }
}

function choice(parent, caption, checked) {
  const box = document.createElement('input'), label = document.createElement('label');
  box.type = 'checkbox';
  box.checked = checked;
  label.className = 'choice';
  label.append(box, caption);
  parent.append(label);
  return box;
}

function staffSection(section, grant) {
  const card = document.createElement('section'), body = document.createElement('fieldset');
  const title = t(label(section.model));
  card.dataset.model = section.model;
  const enabled = choice(card, title, !!grant);
  body.setAttribute('aria-label', title);
  const fields = document.createElement('div');
  fields.className = 'field-options';
  const options = section.fields.map(f => choice(fields, f.label || t(label(f.name)), !!grant?.fields.includes(f.name)));
  body.append(fields);
  const entry = (caption, type, hint) => {
    const group = document.createElement('label'), control = document.createElement('input');
    control.type = type;
    const help = document.createElement('div');
    help.className = 'hint';
    help.textContent = t(hint);
    group.append(t(caption), control, help);
    body.append(group);
    return control;
  };
  const ids = entry('Record IDs', 'text', 'Up to 100 IDs separated by commas. Leave blank for all records.');
  ids.value = grant?.ids.join(', ') || '';
  const until = entry('Access until (UTC)', 'datetime-local', 'Optional. Choose a time within 90 days. Access then closes automatically.');
  until.step = 1;
  if (grant?.until) {
    until.value = new Date(grant.until).toISOString().slice(0,19);
    if (Date.parse(grant.until) <= Date.now()) enabled.checked = false;
  }
  const edit = choice(body, t('Create and edit'), !!grant?.edit);
  const update = () => {
    body.hidden = !enabled.checked;
    body.disabled = !enabled.checked || input('accessMode') === 'full';
    edit.disabled = !section.editable || !!ids.value.trim() || options.some(box => !box.checked);
    if (edit.disabled) edit.checked = false;
    options[0].setCustomValidity(options.some(box => box.checked) ? '' : t('Select at least one field.'));
  };
  card.append(body);
  card.oninput = update;
  update();
  el('grants').append(card);
  return {update, read() {
    if (!enabled.checked) return [];
    const values = ids.value.trim() ? ids.value.split(',').map(id => id.trim()) : [];
    if (values.length > 100 || new Set(values).size !== values.length ||
        values.some(id => !/^[1-9]\d{0,18}$/.test(id) || BigInt(id) > 9223372036854775807n)) {
      throw Error(title + ' · ' + t('Check record IDs and remove duplicates.'));
    }
    const expires = until.value && new Date(until.value + 'Z');
    if (expires && (expires <= Date.now() || expires > Date.now() + 90*86400000)) {
      throw Error(title + ' · ' + t('Check the expiry time in UTC.'));
    }
    return [{model: section.model, fields: section.fields.filter((_, i) => options[i].checked).map(f => f.name),
      ids: values, edit: edit.checked, until: expires ? expires.toISOString() : null}];
  }};
}

async function editAccess(username) {
  const {member, sections} = await request('/access?user=' + encodeURIComponent(username));
  el('staffName').textContent = t('Access') + ' · ' + username;
  el('department').value = member.department;
  el('manager').value = member.manager;
  el('accessMode').value = member.policy.fullRole ? 'full' : 'limited';
  el('grants').replaceChildren();
  const readers = sections.map(section => staffSection(section,
    member.policy.sections.find(g => g.model === section.model)));
  el('accessMode').onchange = () => {
    const full = input('accessMode') === 'full';
    el('limits').hidden = full;
    for (const section of readers) section.update();
  };
  el('accessMode').onchange();
  el('access').hidden = false;
  el('access').scrollIntoView({block:'start'});
  el('closeAccess').onclick = () => { el('access').hidden = true; };
  bind('access', async () => {
    const fullRole = input('accessMode') === 'full';
    if (fullRole && !member.policy.fullRole && !confirm(t('Restore full role access?'))) return;
    const policy = {fullRole, sections: fullRole ? [] : readers.flatMap(section => section.read())};
    await send('/access', {...member, department:input('department').trim(), manager:input('manager').trim(), policy}, 'PUT');
    el('access').hidden = true;
    await members();
    notice(t('Changes saved'));
  });
}
