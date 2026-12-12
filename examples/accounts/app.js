const get = id => document.getElementById(id);
const form = get('credentials');
const change = get('change');
let signup = false;

function message(text, error = false) {
  get('status').textContent = text;
  get('status').classList.toggle('error', error);
}

function mode(create) {
  signup = create;
  form.elements.password.value = '';
  form.elements.password.autocomplete = create ? 'new-password' : 'current-password';
  get('heading').textContent = get('submit').textContent = create ? 'Create account' : 'Sign in';
  get('switch').textContent = create ? 'Sign in' : 'Create account';
  get('hint').hidden = !create;
  message('');
}

function guest() {
  form.reset();
  change.reset();
  change.closest('details').open = false;
  get('guest').hidden = false;
  get('account').hidden = true;
  mode(false);
}

async function request(path, data) {
  const response = await fetch(path, data ? {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Shanraq-Request': '1' },
    body: JSON.stringify(data)
  } : {});
  if (!response.ok) {
    if (response.status === 401 && path !== '/auth/password') guest();
    const reason = (await response.json()).error;
    const messages = {
      invalid_username: 'Check the username format.',
      invalid_password: 'Choose a different password of at least 15 characters.',
      username_taken: 'That username is taken.',
      unauthorized: 'Check your credentials or sign in again.',
      forbidden: 'Access denied (403).',
      too_many_attempts: 'Too many attempts. Try again in a minute.'
    };
    throw new Error(messages[reason] || 'Request failed. Please try again.');
  }
  return response;
}

async function profile(response) {
  const user = await response.json();
  form.reset();
  get('name').textContent = user.username;
  get('roles').textContent = user.roles.join(', ');
  get('grants').textContent = user.permissions.join(', ');
  get('guest').hidden = true;
  get('account').hidden = false;
}

async function perform(action) {
  const buttons = document.querySelectorAll('main button');
  buttons.forEach(b => b.disabled = true);
  message('');
  try { await action(); }
  catch (error) { message(error.message, true); }
  finally { buttons.forEach(b => b.disabled = false); }
}

get('switch').onclick = () => mode(!signup);
form.onsubmit = event => {
  event.preventDefault();
  perform(async () => {
    const data = Object.fromEntries(new FormData(form));
    if (signup) await request('/auth/register', data);
    await request('/auth/login', data);
    await profile(await request('/auth/me'));
  });
};
change.onsubmit = event => {
  event.preventDefault();
  perform(async () => {
    await request('/auth/password', Object.fromEntries(new FormData(change)));
    guest();
    message('Password updated. Sign in again.');
  });
};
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
