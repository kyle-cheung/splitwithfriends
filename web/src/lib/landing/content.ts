/**
 * Copy for the landing page and /how-it-works. The Svelte pages render it for visitors, and `web/landingHtml.ts` writes the same
 * words into index.html at build time for link previews and crawlers that don't run JavaScript.
 */
export const LANDING_TITLE = 'Receipt Club: the easiest way to split bills with friends';
export const LANDING_DESCRIPTION =
  'Split bills with friends for trips, dinners and nights out. Add what you spent and Receipt Club works out who owes what, in any currency. Free, with no app to install.';

export const HERO_HEADLINE = 'The easiest way to split bills with friends.';
export const HERO_SUBCOPY =
  'Add what you spent. Receipt Club keeps the tab and shows who owes what.';
export const HERO_CTA_LABEL = 'Add expense';
export const HERO_EXAMPLES = [
  'Friday dinner $84',
  'Airport taxi $42',
  'Cabin for the weekend $620',
  'Friday drinks $96',
  'Groceries $58.20',
] as const;

export interface LandingStep {
  title: string;
  body: string;
}

export const HOW_IT_WORKS_PATH = '/how-it-works';
export const HOW_IT_WORKS_PAGE_TITLE = 'How to split bills with friends: Receipt Club';
export const HOW_IT_WORKS_DESCRIPTION =
  'Add an expense, see who owes what, and settle up. How Receipt Club splits bills with friends, plus answers on cost, accounts, uneven splits and currencies.';
export const HOW_IT_WORKS_TITLE = 'How it works';
export const HOW_IT_WORKS: readonly LandingStep[] = [
  {
    title: 'Add an expense',
    body: 'Type what it was, how much it cost and who paid. Or scan the receipt.',
  },
  {
    title: 'See who owes what',
    body: 'Everyone’s share is worked out for you, and balances update with every expense.',
  },
  {
    title: 'Settle up',
    body: 'Pay each other back however you like, then mark it settled.',
  },
];

export interface LandingFaq {
  question: string;
  answer: string;
}

export const FAQ_TITLE = 'Questions';
export const FAQS: readonly LandingFaq[] = [
  {
    question: 'What is the easiest way to split a bill with friends?',
    answer:
      'Start a group, add your friends by name, and enter each expense with who paid. Receipt Club divides it up and keeps a running balance, so you settle once at the end instead of after every bill.',
  },
  {
    question: 'Is Receipt Club free?',
    answer: 'Yes. Receipt Club is currently free to use.',
  },
  {
    question: 'Do I need to download an app?',
    answer: 'No. Receipt Club runs in the browser on your phone or computer.',
  },
  {
    question: 'Do my friends need an account?',
    answer:
      'Not for you to split bills with them. Add them by name and start tracking. When they want to see the group, send an invite link and they can claim their spot with a free account.',
  },
  {
    question: 'Can we split a bill unevenly?',
    answer:
      'Yes. Split equally, by exact amounts or by percentage, or leave out whoever wasn’t there. For a restaurant bill, scan the receipt and tap who had each dish, even a pitcher only some of you shared.',
  },
  {
    question: 'Can I split expenses in different currencies?',
    answer:
      'Yes. Add each expense in the currency you paid in, like yen on a trip to Tokyo. Receipt Club tracks every currency exactly, and you can settle an expense in your group’s own currency instead.',
  },
  {
    question: 'How do we pay each other back?',
    answer:
      'Use whatever you already use, such as Venmo, Cash App, Zelle or cash. Receipt Club shows who owes whom and records the payment, but never moves money itself.',
  },
];
