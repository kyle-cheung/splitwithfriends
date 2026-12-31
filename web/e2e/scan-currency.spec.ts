import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { type Api, bar, expect, openApp, test } from './fixtures';

/** Receipt currency defaulting, non-blocking mismatch notes, decimal-safe switching, and math reconciliation. */

const SAMPLE_PHOTO = readFileSync(new URL('../public/icons/icon-192.png', import.meta.url));

const scanDialog = (page: Page) => page.getByRole('dialog', { name: 'Add items' });
const scanButton = (page: Page) => bar(page).getByRole('button', { name: 'Scan receipt' });

async function seedGroup(
  page: Page,
  api: Api,
  opts: { name?: string; defaultCurrency: string; availableCurrencies: string[] },
): Promise<{ id: string }> {
  await api.register();
  const created = await api.call<{ id?: string; group?: { id: string } }>('POST', '/groups', {
    name: opts.name ?? 'Montreal',
    default_currency: opts.defaultCurrency,
    available_currencies: opts.availableCurrencies,
    initial_members: ['Jay', 'Eric'],
  });
  const id = (created.group?.id ?? created.id)!;
  const list = await api.call<{ members: { id: string; display_name: string }[] }>(
    'GET',
    `/groups/${id}/members`,
  );
  await api.call('POST', `/groups/${id}/expenses`, {
    title: 'Airport taxi',
    paid_currency: opts.defaultCurrency,
    paid_amount_minor: 2400,
    paid_by_member_id: list.members[0].id,
    split_type: 'equal',
    split_scope: 'all_group',
    expense_date: '2026-12-28',
    splits: list.members.map((m) => ({ member_id: m.id })),
  });
  await openApp(page);
  return { id };
}

async function openAndScan(page: Page, mockBody: Record<string, unknown>): Promise<void> {
  await page.route('**/api/v1/receipts/scan', (route) =>
    route.fulfill({ status: 200, json: mockBody }),
  );
  await scanButton(page).click();
  const dialog = scanDialog(page);
  await expect(dialog).toBeVisible();
  await dialog.locator('input[type="file"]').first().setInputFiles({
    name: 'receipt.png',
    mimeType: 'image/png',
    buffer: SAMPLE_PHOTO,
  });
  await expect(dialog.getByLabel('Expense title')).toBeVisible();
}

async function selectReceiptCurrency(page: Page, code: string): Promise<void> {
  await scanDialog(page).getByLabel('Receipt currency').click();
  await page.getByRole('option', { name: new RegExp(`^${code}\\b`) }).click();
}

test('bare $ receipt in a CAD group defaults silently to CAD with Save enabled', async ({
  page,
  api,
}) => {
  await seedGroup(page, api, {
    name: 'Montreal',
    defaultCurrency: 'CAD',
    availableCurrencies: ['CAD'],
  });

  await openAndScan(page, {
    receipt_id: null,
    image_url: '',
    provider: 'mock',
    extraction: {
      provider: 'mock',
      merchant: 'Cafe Olimpico',
      description: 'Coffee and pastries',
      expense_date: '2026-12-28',
      currency: 'CAD',
      items: [{ description: 'Cappuccino', quantity: 1, amount_minor: 1250 }],
      extracted_subtotal_minor: 1250,
      computed_subtotal_minor: 1250,
      tax_minor: 0,
      tip_minor: 0,
      fee_minor: 0,
      discount_minor: 0,
      extracted_total_minor: 1250,
      computed_total_minor: 1250,
      confidence: 'high',
      notes: '',
      discrepancies: [
        {
          code: 'MISSING_CURRENCY',
          severity: 'warning',
          field: 'currency',
          message: 'Receipt currency was not detected; using CAD for parsing — please verify.',
        },
      ],
    },
    discrepancies: [
      {
        code: 'MISSING_CURRENCY',
        severity: 'warning',
        field: 'currency',
        message: 'Receipt currency was not detected; using CAD for parsing — please verify.',
      },
    ],
  });

  const dialog = scanDialog(page);
  await expect(dialog.getByLabel('Receipt currency')).toHaveText('CAD', { useInnerText: true });
  await expect(dialog.getByLabel('Item 1 total price')).toHaveValue('12.50');
  await expect(dialog.getByText(/Receipt looks like/)).toHaveCount(0);
  await expect(dialog.getByText(/Check receipt math/)).toHaveCount(0);
  await expect(dialog.getByText(/Review receipt details/)).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Save expense' })).toBeEnabled();
});

test('explicit EUR receipt in a CAD-only group defaults to CAD with a non-blocking info note', async ({
  page,
  api,
}) => {
  await seedGroup(page, api, {
    name: 'Montreal',
    defaultCurrency: 'CAD',
    availableCurrencies: ['CAD'],
  });

  await openAndScan(page, {
    receipt_id: null,
    image_url: '',
    provider: 'mock',
    extraction: {
      provider: 'mock',
      merchant: 'Boulangerie Poilane',
      description: 'Lunch',
      expense_date: '2026-12-28',
      currency: 'EUR',
      detected_currency: 'EUR',
      items: [{ description: 'Tartine', quantity: 1, amount_minor: 1850 }],
      extracted_subtotal_minor: 1850,
      computed_subtotal_minor: 1850,
      tax_minor: 0,
      tip_minor: 0,
      fee_minor: 0,
      discount_minor: 0,
      extracted_total_minor: 1850,
      computed_total_minor: 1850,
      confidence: 'high',
      notes: '',
      discrepancies: [],
    },
    discrepancies: [],
  });

  const dialog = scanDialog(page);
  await expect(dialog.getByLabel('Receipt currency')).toHaveText('CAD', { useInnerText: true });
  await expect(dialog.getByText('Receipt looks like EUR — using CAD.')).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'New EUR group' })).toBeVisible();
  await expect(dialog.getByLabel('Item 1 total price')).toHaveValue('18.50');
  await expect(dialog.locator('.srm-total-amount')).toHaveText('CA$18.50');

  const saveBtn = dialog.getByRole('button', { name: 'Save expense' });
  await expect(saveBtn).toBeEnabled();

  const [req] = await Promise.all([
    page.waitForRequest(
      (r) => r.method() === 'POST' && /\/expenses\/itemized$/.test(r.url()),
    ),
    saveBtn.click(),
  ]);
  expect(req.postDataJSON()).toMatchObject({
    paid_currency: 'CAD',
    settle_currency: 'CAD',
    items: [{ description: 'Tartine', quantity: 1, amount_minor: 1850 }],
  });
  await expect(dialog).toBeHidden();
});

test('switching between CAD and JPY preserves face value and flags non-zero decimals inline', async ({
  page,
  api,
}) => {
  await seedGroup(page, api, {
    name: 'Tokyo & Home',
    defaultCurrency: 'CAD',
    availableCurrencies: ['CAD', 'JPY'],
  });

  await openAndScan(page, {
    receipt_id: null,
    image_url: '',
    provider: 'mock',
    extraction: {
      provider: 'mock',
      merchant: 'Izakaya',
      description: 'Dinner',
      expense_date: '2026-12-28',
      currency: 'CAD',
      detected_currency: '',
      items: [
        { description: 'Ramen', quantity: 1, amount_minor: 1200 },
        { description: 'Gyoza', quantity: 1, amount_minor: 1250 },
      ],
      extracted_subtotal_minor: 2450,
      computed_subtotal_minor: 2450,
      tax_minor: 0,
      tip_minor: 0,
      fee_minor: 0,
      discount_minor: 0,
      extracted_total_minor: 2450,
      computed_total_minor: 2450,
      confidence: 'high',
      notes: '',
      discrepancies: [],
    },
    discrepancies: [],
  });

  const dialog = scanDialog(page);
  const item1Price = dialog.getByLabel('Item 1 total price');
  const item2Price = dialog.getByLabel('Item 2 total price');
  const saveBtn = dialog.getByRole('button', { name: 'Save expense' });

  await expect(item1Price).toHaveValue('12.00');
  await expect(item2Price).toHaveValue('12.50');
  await expect(item1Price).toHaveAttribute('inputmode', 'decimal');

  // Switch CAD -> JPY: "12.00" auto-strips to "12"; "12.50" stays untouched with inline error.
  await selectReceiptCurrency(page, 'JPY');
  await expect(item1Price).toHaveValue('12');
  await expect(item2Price).toHaveValue('12.50');
  await expect(item1Price).toHaveAttribute('inputmode', 'numeric');
  await expect(item2Price).toHaveAttribute('aria-invalid', 'true');
  const errId = await item2Price.getAttribute('aria-describedby');
  expect(errId).toBeTruthy();
  await expect(dialog.locator(`#${errId}`)).toHaveText('Remove decimals for JPY');
  await expect(saveBtn).toBeDisabled();

  // Fix item 2 and set item 1 to 1500 JPY.
  await item2Price.fill('500');
  await expect(dialog.getByText('Remove decimals for JPY', { exact: true })).toHaveCount(0);
  await expect(saveBtn).toBeEnabled();

  await item1Price.fill('1500');
  await expect(dialog.locator('.srm-total-amount')).toHaveText('¥2,000');

  // Switch JPY -> CAD: "1500" stays "1500" (never shifted by 100x to "15.00").
  await selectReceiptCurrency(page, 'CAD');
  await expect(item1Price).toHaveValue('1500');
  await expect(item2Price).toHaveValue('500');
  await expect(item1Price).toHaveAttribute('inputmode', 'decimal');
  await expect(dialog.locator('.srm-total-amount')).toHaveText('CA$2,000.00');
  await expect(saveBtn).toBeEnabled();
});

test('math discrepancy banner clears dynamically once line items reconcile', async ({
  page,
  api,
}) => {
  await seedGroup(page, api, {
    name: 'Montreal',
    defaultCurrency: 'CAD',
    availableCurrencies: ['CAD'],
  });

  await openAndScan(page, {
    receipt_id: null,
    image_url: '',
    provider: 'mock',
    extraction: {
      provider: 'mock',
      merchant: 'Bistro',
      description: 'Lunch',
      expense_date: '2026-12-28',
      currency: 'CAD',
      detected_currency: '',
      items: [{ description: 'Sandwich', quantity: 1, amount_minor: 1000 }],
      extracted_subtotal_minor: 1500,
      computed_subtotal_minor: 1000,
      tax_minor: 0,
      tip_minor: 0,
      fee_minor: 0,
      discount_minor: 0,
      extracted_total_minor: 1500,
      computed_total_minor: 1000,
      confidence: 'high',
      notes: '',
      discrepancies: [
        {
          code: 'SUBTOTAL_MISMATCH',
          severity: 'error',
          field: 'subtotal',
          message: 'Sum of line items (CA$10.00) does not match extracted subtotal (CA$15.00).',
        },
        {
          code: 'TOTAL_MISMATCH',
          severity: 'error',
          field: 'total',
          message: 'Computed total (CA$10.00) does not match extracted receipt total (CA$15.00).',
        },
      ],
    },
    discrepancies: [
      {
        code: 'SUBTOTAL_MISMATCH',
        severity: 'error',
        field: 'subtotal',
        message: 'Sum of line items (CA$10.00) does not match extracted subtotal (CA$15.00).',
      },
      {
        code: 'TOTAL_MISMATCH',
        severity: 'error',
        field: 'total',
        message: 'Computed total (CA$10.00) does not match extracted receipt total (CA$15.00).',
      },
    ],
  });

  const dialog = scanDialog(page);
  await expect(dialog.getByText(/Check receipt math/)).toBeVisible();
  await dialog.getByLabel('Item 1 total price').fill('15.00');
  await expect(dialog.getByText(/Check receipt math/)).toHaveCount(0);
});

test('discrepancy footer uses printed scan currency and clears pre-tip totals', async ({
  page,
  api,
}) => {
  await seedGroup(page, api, {
    name: 'Montreal',
    defaultCurrency: 'CAD',
    availableCurrencies: ['CAD'],
  });

  await openAndScan(page, {
    receipt_id: null,
    image_url: '',
    provider: 'mock',
    extraction: {
      provider: 'mock',
      merchant: 'Cafe de Flore',
      description: 'Dinner',
      expense_date: '2026-12-28',
      currency: 'EUR',
      detected_currency: 'EUR',
      items: [{ description: 'Steak', quantity: 1, amount_minor: 1800 }],
      extracted_subtotal_minor: 2000,
      computed_subtotal_minor: 1800,
      tax_minor: 0,
      tip_minor: 300,
      fee_minor: 0,
      discount_minor: 0,
      extracted_total_minor: 2000,
      computed_total_minor: 2100,
      confidence: 'high',
      notes: '',
      discrepancies: [
        {
          code: 'SUBTOTAL_MISMATCH',
          severity: 'error',
          field: 'subtotal',
          message: 'Sum of line items (€18.00) does not match extracted subtotal (€20.00).',
        },
        {
          code: 'TOTAL_MISMATCH',
          severity: 'error',
          field: 'total',
          message: 'Computed total (€21.00) does not match extracted receipt total (€20.00).',
        },
      ],
    },
    discrepancies: [
      {
        code: 'SUBTOTAL_MISMATCH',
        severity: 'error',
        field: 'subtotal',
        message: 'Sum of line items (€18.00) does not match extracted subtotal (€20.00).',
      },
      {
        code: 'TOTAL_MISMATCH',
        severity: 'error',
        field: 'total',
        message: 'Computed total (€21.00) does not match extracted receipt total (€20.00).',
      },
    ],
  });

  const dialog = scanDialog(page);
  await expect(dialog.getByText('Printed subtotal (EUR): €20.00')).toBeVisible();
  await expect(dialog.getByText('Printed total (EUR): €20.00')).toBeVisible();

  // Updating item to 20.00 reconciles subtotal AND pre-tip total (23.00 - 3.00 tip === 20.00).
  await dialog.getByLabel('Item 1 total price').fill('20.00');
  await expect(dialog.getByText(/Check receipt math/)).toHaveCount(0);
});
