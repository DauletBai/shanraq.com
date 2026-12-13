const get = id => document.getElementById(id);
const form = get('credentials');
let signup = false;
let ticket = '';

function message(text, error = false) {
  get('status').textContent = text;
  get('status').classList.toggle('error', error);
}

function mode(create) {
  signup = create;
  form.elements.password.value = '';
  form.elements.code.value = '';
  form.elements.password.autocomplete = create ? 'new-password' : 'current-password';
  get('heading').textContent = get('submit').textContent = create ? 'Create account' : 'Sign in';
  get('switch').textContent = create ? 'Sign in' : 'Create account';
  get('hint').hidden = !create;
  get('login-factor').hidden = true;
  get('forgot-panel').hidden = get('recovery-panel').hidden = create;
  message('');
}

function clearSetup() {
  ticket = '';
  get('setup-key').textContent = '';
  get('confirm-factor').reset();
  get('confirm-factor').hidden = true;
  get('enroll').hidden = false;
}

function guest() {
  document.querySelectorAll('main form').forEach(f => f.reset());
  document.querySelectorAll('details').forEach(d => d.open = false);
  for (const id of ['name','roles','grants','verified','events','devices','rescue','notices','file-list']) get(id).replaceChildren();
  clearSetup();
  get('preview').replaceChildren();
  get('show-preview').hidden = true;
  preview(false);
  get('language').value = 'en';
  get('guest').hidden = false;
  get('backup').hidden = get('account').hidden = true;
  mode(false);
}

async function request(path, data, method = 'POST') {
  const response = await fetch(path, data ? {
    method,
    headers: data instanceof FormData
      ? { 'X-Shanraq-Request': '1' }
      : { 'Content-Type': 'application/json', 'X-Shanraq-Request': '1' },
    body: data instanceof FormData ? data : JSON.stringify(data)
  } : {});
  if (!response.ok) {
    const reason = (await response.json()).error;
    if (response.status === 401 && !data) guest();
    if (reason === 'mfa_required') {
      get('login-factor').hidden = false;
      form.elements.code.focus();
    }
    const messages = {
      mfa_required: 'Enter a fresh six-digit code from your authenticator.',
      file_too_large: 'Choose a file of 8 MiB or less.',
      image_too_large: 'Choose an image under 12 megapixels and 16,384 pixels per side.',
      invalid_filename: 'Choose a simple filename without paths or control characters.',
      unsupported_file: 'Use a valid JPEG, PNG, PDF or UTF-8 text file with its matching extension.',
      file_not_found: 'This file is no longer available.',
      invalid_username: 'Check the username format.',
      invalid_email: 'Check the recovery address.',
      invalid_password: 'Choose a different password of at least 15 characters.',
      username_taken: 'That username is taken.',
      unauthorized: 'Check your credentials. Use a new code if you already used the last one.',
      forbidden: 'Access denied (403).',
      too_many_attempts: 'Too many attempts. Try again in a minute.'
    };
    throw new Error(messages[reason] || 'Request failed. Please try again.');
  }
  return response;
}

async function perform(action) {
  const buttons = document.querySelectorAll('main button');
  buttons.forEach(b => b.disabled = true);
  message('');
  try { await action(); }
  catch (error) { message(error.message, true); }
  finally { buttons.forEach(b => b.disabled = false); }
}

function row(list, title, detail) {
  const item = document.createElement('div');
  item.className = 'row';
  const text = document.createElement('span');
  const info = document.createElement('small');
  text.textContent = title;
  info.textContent = detail;
  text.append(info);
  item.append(text);
  get(list).append(item);
  return item;
}

async function security() {
  const data = await (await request('/auth/security')).json();
  get('factor-state').textContent = data.mfa ? 'On' : 'Off';
  get('enroll').hidden = data.mfa || !!ticket;
  get('disable').hidden = !data.mfa;
  for (const label of document.querySelectorAll('[data-factor]')) {
    label.hidden = !data.mfa;
    label.querySelector('input').required = data.mfa;
  }
  get('mail-folder').hidden = !data.email;
  get('verified').textContent = data.email || 'No verified address yet.';
  get('devices').replaceChildren();
  get('device-count').textContent = data.devices.length;
  for (const device of data.devices) {
    const item = row('devices', device.label + (device.current ? ' · This session' : ''),
      'Last active ' + new Date(device.last_seen).toLocaleString());
    if (!device.current) {
      const button = document.createElement('button');
      button.className = 'link';
      button.textContent = 'Sign out';
      button.onclick = () => perform(async () => {
        await request('/auth/devices/' + encodeURIComponent(device.id), {}, 'DELETE');
        await security();
        message('Device signed out.');
      });
      item.append(button);
    }
  }
  get('events').replaceChildren();
  for (const event of data.events) {
    const action = event.action.replaceAll('_', ' ').replace('mfa', 'MFA');
    row('events', action[0].toUpperCase() + action.slice(1), new Date(event.at).toLocaleString());
  }
}

async function profile(response) {
  const user = await response.json();
  form.reset();
  get('name').textContent = user.username;
  get('roles').textContent = user.roles.join(', ');
  get('grants').textContent = user.permissions.join(', ');
  get('guest').hidden = true;
  get('account').hidden = false;
  await security();
  await notices();
  await listFiles();
}

function preview(show) {
  get('preview').hidden = !show;
  get('show-preview').textContent = show ? 'Hide email preview' : 'Show email preview';
  get('show-preview').setAttribute('aria-expanded', String(show));
}

async function notices(before = '') {
  const page = await (await request('/notifications?before=' + encodeURIComponent(before))).json();
  const list = get('notices');
  if (!before) list.replaceChildren();
  if (!list.children.length && !page.items.length) list.textContent = 'Your inbox is empty.';
  for (const item of page.items) {
    const article = document.createElement('article');
    article.className = 'notice';
    const title = document.createElement('strong');
    title.textContent = item.subject;
    const body = document.createElement('p');
    body.textContent = item.text;
    const actions = document.createElement('div');
    actions.className = 'actions';
    const date = document.createElement('time');
    date.dateTime = item.created_at;
    date.textContent = new Date(item.created_at).toLocaleString();
    actions.append(date);
    if (!item.read_at) {
      article.classList.add('unread');
      const button = document.createElement('button');
      button.className = 'link';
      button.textContent = 'Mark as read';
      button.onclick = () => perform(async () => {
        await request('/notifications/' + encodeURIComponent(item.id) + '/read', {});
        article.classList.remove('unread');
        button.remove();
      });
      actions.append(button);
    }
    article.append(title, body, actions);
    list.append(article);
  }
  get('more').hidden = !page.next;
  get('more').onclick = () => perform(() => notices(page.next));
}

get('show-preview').onclick = () => preview(get('preview').hidden);
get('notify').onclick = () => perform(async () => {
  const lang = get('language').value;
  const result = await (await request('/demo/notifications?lang=' + lang, {})).json();
  // Copy only the text from the report template. Never mount email markup.
  const email = new DOMParser().parseFromString(result.html, 'text/html');
  const panel = get('preview');
  panel.lang = email.documentElement.lang;
  panel.replaceChildren();
  for (const tag of ['strong', 'h1', 'p']) {
    const field = document.createElement(tag === 'h1' ? 'h2' : tag);
    field.textContent = email.querySelector(tag).textContent;
    panel.append(field);
  }
  get('show-preview').hidden = false;
  preview(false);
  await notices();
  await listFiles();
});

function submit(id, action) {
  const target = get(id);
  target.onsubmit = event => {
    event.preventDefault();
    perform(() => action(Object.fromEntries(new FormData(target))));
  };
}

get('switch').onclick = () => mode(!signup);
get('refresh').onclick = () => perform(security);
get('cancel-factor').onclick = clearSetup;
get('saved').onclick = () => {
  guest();
  message('Sign in with your password and a fresh authenticator code.');
};

submit('credentials', async data => {
  if (signup) {
    await request('/auth/register', { username: data.username, password: data.password });
    mode(false);
  }
  await request('/auth/login', data);
  await profile(await request('/auth/me'));
});
submit('enroll', async data => {
  const setup = await (await request('/auth/mfa/start', data)).json();
  get('enroll').reset();
  get('enroll').hidden = true;
  get('setup-key').textContent = setup.secret;
  ticket = setup.ticket;
  get('confirm-factor').hidden = false;
});
submit('confirm-factor', async data => {
  const result = await (await request('/auth/mfa/confirm', { ...data, ticket })).json();
  guest();
  get('guest').hidden = true;
  get('rescue').textContent = result.recovery_code;
  get('backup').hidden = false;
  get('saved').focus();
});
submit('email', async data => {
  await request('/auth/email/start', data);
  get('email').reset();
  get('confirm-email').elements.token.focus();
  message('Open the latest message in the local folder. The code expires in 15 minutes.');
});
submit('forgot', async data => {
  await request('/auth/forgot', data);
  message('If a verified address exists, check the local folder for a reset code.');
});
for (const [id, route, notice] of [
  ['change', 'password', 'Password updated.'],
  ['confirm-email', 'email/confirm', 'Recovery email verified.'],
  ['reset', 'reset', 'Password reset.'],
  ['disable', 'mfa/disable', 'Two-factor authentication disabled.'],
  ['recover', 'mfa/recover', 'Authenticator removed. Set up a new one after signing in.']
]) {
  submit(id, async data => {
    if (id === 'reset') data.username = get('forgot').elements.username.value;
    await request('/auth/' + route, data);
    guest();
    message(notice + ' Sign in again.');
  });
}
for (const button of document.querySelectorAll('[data-check]')) {
  button.onclick = () => perform(async () => {
    await request(button.dataset.check);
    message('Access granted (204).');
  });
}
for (const button of document.querySelectorAll('[data-logout]')) {
  button.onclick = () => perform(async () => {
    await request(button.dataset.logout, {});
    guest();
    message('Signed out.');
  });
}
perform(async () => {
  const response = await fetch('/auth/me');
  if (response.ok) await profile(response);
  else if (response.status !== 401) message('Unable to load the session.', true);
});
