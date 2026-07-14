const state = { accounts: [], selected: new Set(), results: [] };
const $ = (s) => document.querySelector(s);

async function api(path, options = {}) {
  const response = await fetch(path, { headers: { "Content-Type": "application/json", ...(options.headers || {}) }, ...options });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw Object.assign(new Error(data.error || `请求失败：${response.status}`), { data });
  return data;
}

async function loadAccounts() {
  const data = await api("/api/accounts");
  state.accounts = data.accounts || [];
  const valid = new Set(state.accounts.map(a => a.id));
  state.selected = new Set([...state.selected].filter(id => valid.has(id)));
  renderAccounts();
}

function filteredAccounts() {
  const keyword = $("#search").value.trim().toLowerCase();
  return keyword ? state.accounts.filter(a => a.email.toLowerCase().includes(keyword)) : state.accounts;
}

function renderAccounts() {
  const list = $("#account-list");
  const accounts = filteredAccounts();
  list.innerHTML = accounts.map(a => `<label class="account-row"><input class="account-check" type="checkbox" data-id="${a.id}" ${state.selected.has(a.id) ? "checked" : ""}><div class="account-main"><span class="avatar">${escapeHTML(a.email[0].toUpperCase())}</span><span class="account-email">${escapeHTML(a.email)}</span></div><span class="account-date">更新于 ${formatDate(a.updated_at)}</span></label>`).join("");
  $("#empty").classList.toggle("hidden", state.accounts.length > 0);
  list.classList.toggle("hidden", state.accounts.length === 0);
  $("#total").textContent = state.accounts.length;
  $("#selected-count").textContent = state.selected.size;
  $("#select-all").checked = accounts.length > 0 && accounts.every(a => state.selected.has(a.id));
  $("#select-all").indeterminate = accounts.some(a => state.selected.has(a.id)) && !accounts.every(a => state.selected.has(a.id));
  document.querySelectorAll(".account-check").forEach(el => el.addEventListener("change", () => {
    el.checked ? state.selected.add(el.dataset.id) : state.selected.delete(el.dataset.id);
    renderAccounts();
  }));
}

$("#open-import").addEventListener("click", () => $("#import-dialog").showModal());
$("#search").addEventListener("input", renderAccounts);
$("#select-all").addEventListener("change", e => {
  filteredAccounts().forEach(a => e.target.checked ? state.selected.add(a.id) : state.selected.delete(a.id));
  renderAccounts();
});
$("#concurrency").addEventListener("input", e => $("#concurrency-value").textContent = e.target.value);
$("#file").addEventListener("change", async e => { if (e.target.files[0]) $("#import-content").value = await e.target.files[0].text(); });
$("#drop-zone").addEventListener("dragover", e => e.preventDefault());
$("#drop-zone").addEventListener("drop", async e => { e.preventDefault(); if (e.dataTransfer.files[0]) $("#import-content").value = await e.dataTransfer.files[0].text(); });

$("#do-import").addEventListener("click", async () => {
  const button = $("#do-import"); button.disabled = true; $("#import-error").textContent = "";
  try {
    const data = await api("/api/accounts/import", { method: "POST", body: JSON.stringify({ content: $("#import-content").value, delimiter: $("#delimiter").value }) });
    const rejected = data.rejected?.length ? `，拒绝 ${data.rejected.length} 行` : "";
    toast(`导入完成：新增 ${data.added}，更新 ${data.updated}${rejected}`);
    $("#import-dialog").close(); $("#import-content").value = ""; await loadAccounts();
  } catch (error) {
    const lines = error.data?.rejected?.slice(0, 8).map(x => `第 ${x.line} 行：${x.reason}`).join("\n");
    $("#import-error").textContent = `${error.message}${lines ? "\n" + lines : ""}`;
  } finally { button.disabled = false; }
});

$("#delete").addEventListener("click", async () => {
  const ids = [...state.selected]; if (!ids.length) return toast("请先选择邮箱");
  if (!confirm(`确定删除选中的 ${ids.length} 个邮箱吗？`)) return;
  const data = await api("/api/accounts/delete", { method: "POST", body: JSON.stringify({ ids }) });
  state.selected.clear(); toast(`已删除 ${data.deleted} 个邮箱`); await loadAccounts();
});

$("#export").addEventListener("click", async () => {
  const response = await fetch("/api/accounts/export", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ids: [...state.selected], delimiter: $("#delimiter").value || "----" }) });
  if (!response.ok) return toast("导出失败");
  const blob = await response.blob(), url = URL.createObjectURL(blob), a = document.createElement("a");
  a.href = url; a.download = "appleemail-accounts.txt"; a.click(); URL.revokeObjectURL(url);
});

$("#fetch").addEventListener("click", async () => {
  const ids = [...state.selected]; if (!ids.length) return toast("请先选择至少一个邮箱");
  const button = $("#fetch"); button.disabled = true; button.textContent = `正在取件（${ids.length}）…`;
  $("#success-count").textContent = "…"; $("#failure-count").textContent = "…";
  try {
    const data = await api("/api/fetch", { method: "POST", body: JSON.stringify({ ids, mailbox: $("#mailbox").value, mode: $("#mode").value, concurrency: Number($("#concurrency").value), api_password: $("#api-password").value }) });
    state.results = data.results || []; renderResults(); await loadAccounts();
  } catch (error) { toast(error.message); }
  finally { button.disabled = false; button.textContent = "开始批量取件"; }
});

function renderResults() {
  const success = state.results.filter(r => r.ok).length, failure = state.results.length - success;
  $("#success-count").textContent = success; $("#failure-count").textContent = failure;
  $("#result-summary").textContent = `共 ${state.results.length} 个账户，成功 ${success}，失败 ${failure}`;
  $("#results-panel").classList.remove("hidden");
  $("#results").innerHTML = state.results.map((result, resultIndex) => {
    if (!result.ok) return `<article class="result-card"><div class="result-head"><strong>${escapeHTML(result.email || result.id)}</strong><span class="badge fail">失败</span></div><div class="mail-row"><span class="muted">${escapeHTML(result.error || "未知错误")}</span><span>HTTP ${result.status || "—"}</span><span>${result.duration_ms} ms</span><span></span></div></article>`;
    const envelope = result.data || {}, mails = normalizeMails(envelope.data);
    const rows = mails.length ? mails.map((m, mailIndex) => `<div class="mail-row"><span class="muted">${escapeHTML(sender(m))}</span><span class="subject">${escapeHTML(m.subject || "（无主题）")}</span><span class="muted">${formatDate(m.date)}</span><span><span class="code">${escapeHTML(codeOf(m))}</span> <button data-result="${resultIndex}" data-mail="${mailIndex}">查看</button></span></div>`).join("") : `<div class="mail-row"><span class="muted">没有邮件</span><span></span><span></span><span></span></div>`;
    return `<article class="result-card"><div class="result-head"><strong>${escapeHTML(result.email)}</strong><span><span class="muted">${result.duration_ms} ms</span> <span class="badge ok">成功 · ${mails.length} 封</span></span></div>${rows}</article>`;
  }).join("");
  document.querySelectorAll("[data-result][data-mail]").forEach(button => button.addEventListener("click", () => openMail(Number(button.dataset.result), Number(button.dataset.mail))));
}

function normalizeMails(data) { if (!data) return []; return Array.isArray(data) ? data : [data]; }
function sender(mail) { const from = mail.from; return typeof from === "string" ? from : from?.address || from?.name || mail.sender || "未知发件人"; }
function codeOf(mail) { if (mail.code) return String(mail.code); const text = `${mail.subject || ""} ${mail.text || ""} ${mail.html || ""}`; return text.match(/(?<!\d)\d{6}(?!\d)/)?.[0] || "—"; }
function openMail(resultIndex, mailIndex) {
  const result = state.results[resultIndex], mail = normalizeMails(result.data?.data)[mailIndex];
  $("#mail-title").textContent = mail.subject || "（无主题）";
  const content = mail.html || `<pre>${escapeHTML(mail.text || mail.body || JSON.stringify(mail, null, 2))}</pre>`;
  $("#mail-content").innerHTML = `<div class="mail-meta"><span>邮箱</span><b>${escapeHTML(result.email)}</b><span>发件人</span><b>${escapeHTML(sender(mail))}</b><span>时间</span><b>${escapeHTML(formatDate(mail.date))}</b><span>验证码</span><b class="code">${escapeHTML(codeOf(mail))}</b></div><div class="mail-body">${sanitizeHTML(content)}</div>`;
  $("#mail-dialog").showModal();
}
$("#close-mail").addEventListener("click", () => $("#mail-dialog").close());
$("#clear-results").addEventListener("click", () => { state.results = []; $("#results-panel").classList.add("hidden"); $("#success-count").textContent = "—"; $("#failure-count").textContent = "—"; });

function sanitizeHTML(html) {
  const doc = new DOMParser().parseFromString(String(html), "text/html");
  doc.querySelectorAll("script,style,iframe,object,embed,form,link,meta").forEach(el => el.remove());
  doc.querySelectorAll("*").forEach(el => [...el.attributes].forEach(attr => { if (attr.name.startsWith("on") || ["srcdoc"].includes(attr.name) || (["href","src"].includes(attr.name) && !/^(https?:|mailto:|data:image\/)/i.test(attr.value))) el.removeAttribute(attr.name); }));
  return doc.body.innerHTML;
}
function escapeHTML(value) { return String(value ?? "").replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c])); }
function formatDate(value) { if (!value) return "—"; const d = new Date(value); return Number.isNaN(d.getTime()) ? String(value) : d.toLocaleString("zh-CN", { hour12:false }); }
function toast(message) { const el = $("#toast"); el.textContent = message; el.classList.add("show"); clearTimeout(toast.timer); toast.timer = setTimeout(() => el.classList.remove("show"), 3200); }

loadAccounts().catch(error => toast(error.message));
