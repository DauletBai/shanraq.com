// The demo passes only the server-generated ID in file paths.
function fileEntry(file) {
  const path = '/files/' + file.id;
  const article = document.createElement('article');
  article.className = 'file';
  const info = document.createElement('div');
  info.className = 'file-info';
  if (file.width) {
    const image = document.createElement('img');
    image.src = path + '/preview';
    image.alt = '';
    image.loading = 'lazy';
    info.append(image);
  }
  const description = document.createElement('div');
  const name = document.createElement('strong');
  name.textContent = file.name;
  const size = file.size < 1024 ? file.size + ' B' : (file.size / 1024).toFixed(1) + ' KiB';
  description.append(name, (file.public ? 'Public' : 'Private') + ' · ' + size);
  if (file.width) description.append(' · ' + file.width + ' × ' + file.height);
  info.append(description);

  const actions = document.createElement('div');
  actions.className = 'actions';
  const download = document.createElement('a');
  download.href = path;
  download.textContent = 'Download';
  const share = document.createElement('button');
  share.className = 'link';
  share.textContent = file.public ? 'Public link' : 'Temporary link';
  const result = document.createElement('label');
  result.hidden = true;
  share.onclick = () => perform(async () => {
    const link = file.public ? { url: '/public' + path } : await (await request(path + '/link', {})).json();
    const url = document.createElement('input');
    url.readOnly = true;
    url.value = new URL(link.url, location.origin).href;
    url.onfocus = () => url.select();
    result.textContent = link.expires_at
      ? 'Anyone with this link can download until ' + new Date(link.expires_at).toLocaleTimeString() + '.'
      : 'Anyone with this link can download the file.';
    result.append(url);
    result.hidden = false;
    url.focus();
    url.select();
  });
  const remove = document.createElement('button');
  remove.className = 'link';
  remove.textContent = 'Delete';
  remove.onclick = () => {
    if (!confirm('Delete “' + file.name + '” and revoke its download links?')) return;
    perform(async () => {
      await request(path, {}, 'DELETE');
      await listFiles();
      message('File deleted.');
    });
  };
  actions.append(download, share, remove);
  article.append(info, actions, result);
  return article;
}

async function listFiles(before = '') {
  const page = await (await request('/files?before=' + encodeURIComponent(before))).json();
  const list = get('file-list');
  if (!before) list.replaceChildren();
  if (!before && !page.items.length) list.textContent = 'No files yet.';
  for (const file of page.items) list.append(fileEntry(file));
  get('older-files').hidden = !page.next;
  get('older-files').onclick = () => perform(() => listFiles(page.next));
}

function describeVisibility() {
  get('visibility-note').textContent = get('visibility').value === 'public'
    ? 'Anyone with the public link can download this file until you delete it.'
    : 'Only you can download a private file unless you share a temporary link.';
}

document.addEventListener('DOMContentLoaded', () => {
  const upload = get('upload');
  get('visibility').onchange = describeVisibility;
  upload.onreset = () => queueMicrotask(describeVisibility);
  upload.onsubmit = event => {
    event.preventDefault();
    perform(async () => {
      const data = new FormData(upload);
      if (data.get('file').size > 8 * 1024 * 1024) throw new Error('Choose a file of 8 MiB or less.');
      await request('/files?visibility=' + get('visibility').value, data);
      upload.reset();
      await listFiles();
      message('File uploaded.');
    });
  };
});
