export function formatExpense(title, amount) {
  const cleanTitle = String(title || '').trim();
  const num = Number(amount);
  if (!cleanTitle || !Number.isFinite(num) || num <= 0) {
    throw new Error('Invalid expense');
  }
  return `${cleanTitle}: $${num.toFixed(2)}`;
}

function saveExpenseAsync(entry) {
  return new Promise((resolve) => {
    setTimeout(() => resolve(entry), 80);
  });
}

if (typeof document !== 'undefined') {
  const form = document.getElementById('expense-form');
  const titleInput = document.getElementById('title');
  const amountInput = document.getElementById('amount');
  const statusEl = document.getElementById('status');
  const listEl = document.getElementById('expense-list');
  let isSubmitting = false;

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (isSubmitting) return;
    isSubmitting = true;
    try {
      const formatted = formatExpense(titleInput.value, amountInput.value);
      statusEl.textContent = 'Saving...';
      await saveExpenseAsync(formatted);
      const li = document.createElement('li');
      li.textContent = formatted;
      listEl.appendChild(li);
      statusEl.textContent = 'Saved';
    } finally {
      isSubmitting = false;
    }
  });
}
