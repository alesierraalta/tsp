export function validateName(name) {
  const clean = String(name || '').trim();
  if (clean.length < 2) {
    throw new Error('Display name must be at least 2 characters');
  }
  return clean;
}

function saveProfileAsync(name) {
  return new Promise((resolve) => {
    setTimeout(() => resolve(name), 120);
  });
}

if (typeof document !== 'undefined') {
  const form = document.getElementById('profile-form');
  const nameInput = document.getElementById('display-name');
  const submitBtn = document.getElementById('submit-btn');
  const statusEl = document.getElementById('status');

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    submitBtn.disabled = true;
    try {
      const clean = validateName(nameInput.value);
      statusEl.textContent = 'Saving...';
      await saveProfileAsync(clean);
      statusEl.textContent = 'Saved';
    } finally {
      submitBtn.disabled = false;
    }
  });
}
