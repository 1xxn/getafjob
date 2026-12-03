document.addEventListener('DOMContentLoaded', async () => {
  const unpairedView = document.getElementById('unpaired-view');
  const pairedView = document.getElementById('paired-view');
  const statusBadge = document.getElementById('status-badge');
  const userNameEl = document.getElementById('user-name');
  const serverUrlEl = document.getElementById('connected-server');
  const pairForm = document.getElementById('pair-form');
  const pairError = document.getElementById('pair-error');
  const pairBtn = document.getElementById('pair-btn');
  const inspectBtn = document.getElementById('inspect-btn');
  const addJobBtn = document.getElementById('add-job-btn');
  const addJobResult = document.getElementById('add-job-result');
  const t = (key) => chrome.i18n.getMessage(key);
  addJobBtn.textContent = t('addJob');
  const dashboardBtn = document.getElementById('dashboard-btn');
  const unpairBtn = document.getElementById('unpair-btn');

  function updateStatus(isPaired, auth) {
    if (isPaired) {
      statusBadge.textContent = 'Connected';
      statusBadge.className = 'badge connected';
      userNameEl.textContent = auth.userName || 'User';
      serverUrlEl.textContent = auth.serverUrl || '';
      unpairedView.hidden = true;
      pairedView.hidden = false;
    } else {
      statusBadge.textContent = 'Disconnected';
      statusBadge.className = 'badge disconnected';
      unpairedView.hidden = false;
      pairedView.hidden = true;
    }
  }

  // Check initial state
  chrome.runtime.sendMessage({ type: 'GET_STATUS' }, (res) => {
    if (res && res.success) {
      updateStatus(res.paired, res.auth);
    }
  });

  pairForm.addEventListener('submit', (e) => {
    e.preventDefault();
    pairError.hidden = true;
    pairBtn.disabled = true;
    pairBtn.textContent = 'Connecting...';

    const serverUrl = document.getElementById('server-url').value.trim();
    const code = document.getElementById('pair-code').value.trim();

    chrome.runtime.sendMessage({ type: 'PAIR', serverUrl, code }, (res) => {
      pairBtn.disabled = false;
      pairBtn.textContent = 'Connect Extension';

      if (res && res.success) {
        chrome.runtime.sendMessage({ type: 'GET_STATUS' }, (st) => {
          updateStatus(true, st.auth);
        });
      } else {
        pairError.textContent = res ? res.error : 'Connection failed';
        pairError.hidden = false;
      }
    });
  });

  // Sends the job open in the active tab (#686): the content script collects only its job markup.
  const jobErrors = {
    'import.no_job': 'jobNone',
    'import.invalid_url': 'jobInvalid',
    'import.page_too_large': 'jobTooLarge',
    too_large: 'jobTooLarge',
  };
  function showJobResult(key, ok) {
    addJobResult.textContent = t(key);
    addJobResult.className = ok ? 'result-msg' : 'error-msg';
    addJobResult.hidden = false;
  }
  addJobBtn.addEventListener('click', async () => {
    addJobBtn.disabled = true;
    addJobBtn.textContent = t('addJobBusy');
    addJobResult.hidden = true;
    const done = (key, ok) => {
      addJobBtn.disabled = false;
      addJobBtn.textContent = t('addJob');
      showJobResult(key, ok);
    };
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (!tab || !tab.id) {
      done('jobNone', false);
      return;
    }
    chrome.tabs.sendMessage(tab.id, { type: 'COLLECT_JOB' }, (job) => {
      if (chrome.runtime.lastError || !job) {
        done('jobNone', false);
        return;
      }
      if (!job.success) {
        done(jobErrors[job.error] || 'jobFailed', false);
        return;
      }
      chrome.runtime.sendMessage({ type: 'IMPORT_JOB', url: job.url, page: job.page }, (res) => {
        if (res && res.success) {
          const outcome = { new: 'jobNew', known: 'jobKnown', hidden: 'jobHidden' }[res.data.outcome];
          done(outcome || 'jobFailed', Boolean(outcome));
          return;
        }
        const code = res && res.error ? res.error.split(' ')[0] : '';
        done(jobErrors[code] || 'jobFailed', false);
      });
    });
  });

  inspectBtn.addEventListener('click', async () => {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (tab && tab.id) {
      chrome.tabs.sendMessage(tab.id, { type: 'TRIGGER_INSPECT' }, () => {
        window.close();
      });
    }
  });

  dashboardBtn.addEventListener('click', async () => {
    chrome.runtime.sendMessage({ type: 'GET_STATUS' }, (res) => {
      if (res && res.auth && res.auth.serverUrl) {
        chrome.tabs.create({ url: res.auth.serverUrl });
      }
    });
  });

  unpairBtn.addEventListener('click', () => {
    if (confirm('Disconnect from this getafjob instance?')) {
      chrome.runtime.sendMessage({ type: 'UNPAIR' }, () => {
        updateStatus(false, {});
      });
    }
  });
});
