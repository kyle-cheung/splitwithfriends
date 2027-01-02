<script lang="ts">
  import { getContactMailto, LEGAL_CONFIG } from '../legal';

  interface Props {
    onNavigatePrivacy?: (hash?: string) => void;
  }

  let { onNavigatePrivacy }: Props = $props();

  const contactMailto = getContactMailto();

  function handlePrivacyLink(e: MouseEvent, hash?: string): void {
    if (!onNavigatePrivacy) return;
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    e.preventDefault();
    onNavigatePrivacy(hash);
  }
</script>

<article class="legal-doc">
  <header class="legal-title-block">
    <h1>Terms of Service</h1>
    <p class="legal-effective">Effective {LEGAL_CONFIG.effectiveDate}</p>
  </header>

  <p>
    {LEGAL_CONFIG.productName} helps friends split bills and keep track of who owes whom.
    These Terms are the agreement between you and {LEGAL_CONFIG.operatorLegalName}
    ("{LEGAL_CONFIG.productName}", "we", "us") when you use the service at {LEGAL_CONFIG.domain}.
  </p>

  <aside class="legal-summary" aria-label="Summary">
    <p class="legal-summary-title">The short version</p>
    <ul>
      <li>{LEGAL_CONFIG.productName} is a shared notebook for expenses. It never holds or moves money.</li>
      <li>AI reads your receipts and sometimes gets them wrong. Check the numbers before anyone pays.</li>
      <li>Anyone with a share link can open it, so be careful where you post one.</li>
      <li>This is an early release. Keep your own copy of anything important.</li>
    </ul>
    <p class="legal-summary-note">
      The summary is here to help. The full Terms below are what apply.
    </p>
  </aside>

  <h2 id="who-can-use">1. Who can use {LEGAL_CONFIG.productName}</h2>
  <p>
    You must be at least 18 and able to enter into a contract. By creating an account or using the service,
    you agree to these Terms. If you don't agree, please don't use it.
  </p>
  <p>
    These Terms cover the service we run at {LEGAL_CONFIG.domain}. The source code has its own license.
    If you use a copy of the software hosted by someone else, that person is responsible for it, not us.
  </p>

  <h2 id="your-account">2. Your account</h2>
  <p>
    Sign in with Google or with an email address and password. Use an email address that belongs to you:
    to create an account by email, you enter a code we send there. Keep your password private, and tell us
    if you think someone else has access.
  </p>
  <p>
    If you sign in with Google using the same verified email address as an existing {LEGAL_CONFIG.productName}
    account that used a password, we link your Google account to it. We now verify email addresses at signup,
    but older password accounts were never verified. So for every password account, that first-time link also
    removes the old password, signs out existing sessions, revokes existing API tokens, and clears saved
    payout details so nobody else can retain access. After linking, use Google to sign in and re-add your
    payout details in Settings if needed.
  </p>
  <p>
    There is no self-service password reset yet. If you get locked out, email us. We may need to confirm
    that the account is yours.
  </p>

  <h2 id="not-a-bank">3. We are not a bank or payment service</h2>
  <p>
    {LEGAL_CONFIG.productName} records expenses, calculates balances and notes repayments that people tell us
    about. That's all it does with money.
  </p>
  <ul>
    <li>We are not a bank, money transmitter, payment processor, escrow service, lender or debt collector.</li>
    <li>We never hold, receive or send funds, and we don't ask for your bank or card login.</li>
    <li>
      Buttons for Venmo and Cash App open those services. Interac e-Transfer and Zelle details are shown for
      you to copy. Any payment happens between you, the other person and that provider, under that provider's terms.
    </li>
    <li>
      We don't check who owns a payout handle. <strong>Confirm the recipient and amount before you send money.</strong>
      We can't reverse a payment.
    </li>
    <li>Marking something as settled only updates the record. It doesn't prove that a payment was made.</li>
  </ul>
  <p>
    Balances are a convenience for your group. They are not financial, tax, accounting or legal advice, and
    we don't decide who owes what. If you disagree with someone about a bill, that is for the two of you to sort out.
  </p>

  <h2 id="ai-and-fx">4. AI scans and currency conversion</h2>
  <p>
    <strong>Receipt scans.</strong> We use third-party AI to turn a receipt photo into line items. It can
    misread prices, quantities, tax, tips, dates or currencies, or miss items altogether. Our warnings won't
    catch every mistake. Review each scan before you save it or ask anyone to pay.
  </p>
  <p>
    <strong>Exchange rates.</strong> Converted amounts use daily reference rates from third parties, or rates
    that someone in your group typed in. They may be delayed, unavailable or different from what your bank
    or payment app charges. Treat them as estimates.
  </p>

  <h2 id="your-content">5. What you add</h2>
  <p>You keep ownership of the receipts, names, notes and other content you add.</p>
  <p>
    You give us permission to store, copy, process and display that content only as needed to run, secure
    and support {LEGAL_CONFIG.productName}. That includes showing it to people in your groups or with your
    share links, and sending receipt photos to our AI provider when you scan them. The permission is worldwide
    and royalty-free. It ends when the content is deleted from our systems, apart from copies we keep for the
    reasons in our
    <a href="/privacy" onclick={(e) => handlePrivacyLink(e)}>Privacy Policy</a>.
  </p>
  <p>Please make sure that you:</p>
  <ul>
    <li>have the right to upload what you upload;</li>
    <li>cover card numbers, health details and anything else on a receipt that your group doesn't need to see; and</li>
    <li>have a good reason to add a friend's name or details, and that they'd be comfortable with it.</li>
  </ul>
  <p>
    Other people in a group can edit or delete its shared expenses. Those records may stay in the group after
    you leave.
  </p>

  <h2 id="links-and-tokens">6. Share links and API tokens</h2>
  <p>
    <strong>Group invite links</strong> (<code>/join/…</code>) let someone join your group and see its full
    history. <strong>Bill links</strong> (<code>/e/…</code>) let anyone who has the link see that bill. If
    they sign in and join, they become members of your group and can see its other expenses and members.
    Guests who joined through a bill link earlier and haven't joined the group since still see only their
    bills, the receipt photo and the payer's payout details.
  </p>
  <p>
    Treat both kinds of link like a key. If one gets out, reset it in the app. Resetting either link stops
    new people from using the old one, but doesn't remove people who already joined the group. Resetting a
    bill link does remove earlier bill guests' access to that bill. Resetting either link can't erase copies
    someone already saved.
  </p>
  <p>
    <strong>API tokens</strong> (they start with <code>swf_</code>) let scripts and AI agents act as you,
    within the permissions you choose. You are responsible for what they do. Grant only the access a tool
    needs, never post a token publicly, and revoke it in Settings if it might be exposed.
  </p>

  <h2 id="fair-use">7. Fair use</h2>
  <p>Don't:</p>
  <ul>
    <li>break the law, commit fraud, or use {LEGAL_CONFIG.productName} to harass or impersonate anyone;</li>
    <li>upload malware, or content that is illegal or that you have no right to share;</li>
    <li>access other people's accounts, groups, bills or receipts without permission, or guess at links and tokens;</li>
    <li>get around rate limits, scan limits or security controls, or open multiple accounts to do so;</li>
    <li>overload the service, scrape it, or resell its receipt scanning; or</li>
    <li>send payment requests that you know are false.</li>
  </ul>
  <p>
    We limit how often people can make requests and scan receipts, and we may change those limits.
  </p>
  <p>
    Found a security problem? Email
    {#if contactMailto}
      <a href={contactMailto}>{LEGAL_CONFIG.contactEmail}</a>
    {:else}
      {LEGAL_CONFIG.contactEmail}
    {/if}
    and give us a reasonable chance to fix it before you share it. Please test only with your own accounts and data.
  </p>

  <h2 id="early-release">8. An early release</h2>
  <p>
    {LEGAL_CONFIG.productName} is at version 0.1 and is currently free. Features may change, break or
    disappear, and the service may go down.
    <strong>Data loss is possible, so keep your original receipts and your own record of anything important.</strong>
  </p>
  <p>
    If we start charging for something, we'll tell you the price first and you can choose whether to pay.
    If we shut the service down, we'll try to give you at least 30 days' notice so you can save your data.
  </p>

  <h2 id="ending-things">9. Ending things</h2>
  <p>
    You can stop at any time. To delete your account, email
    {#if contactMailto}
      <a href={contactMailto}>{LEGAL_CONFIG.contactEmail}</a>.
    {:else}
      {LEGAL_CONFIG.contactEmail}.
    {/if}
    The
    <a href="/privacy#your-choices" onclick={(e) => handlePrivacyLink(e, '#your-choices')}>Privacy Policy</a>
    explains what is deleted and what stays with your groups.
  </p>
  <p>
    We may limit, suspend or close an account that breaks these Terms, puts others at risk or creates legal
    trouble for us. We'll tell you why and give you a chance to respond when that's practical and legal.
    Sections 3, 4, 10, 11 and 12 continue to apply after your account closes.
  </p>

  <h2 id="no-warranty">10. No warranty</h2>
  <p>
    To the extent the law allows, {LEGAL_CONFIG.productName} is provided "as is" and "as available", without
    warranties of any kind. That includes implied warranties of merchantability, fitness for a particular
    purpose and non-infringement. We don't promise that the service will be uninterrupted, secure or
    error-free, or that scans, balances and conversions will be correct.
  </p>

  <h2 id="liability">11. Limits on our liability</h2>
  <p>To the extent the law allows, we aren't liable for:</p>
  <ul>
    <li>indirect, incidental, special, consequential or punitive damages;</li>
    <li>lost profits, data or goodwill;</li>
    <li>payments sent to the wrong person or in the wrong amount;</li>
    <li>disputes between people who use {LEGAL_CONFIG.productName}; or</li>
    <li>the actions of payment apps and other third-party services.</li>
  </ul>
  <p>
    Our total liability for all claims relating to {LEGAL_CONFIG.productName} is limited to the greater of
    US$100 and the amount you paid us in the 12 months before the claim arose.
  </p>
  <p>
    Some places don't allow certain exclusions or limits.
    <strong>Nothing in these Terms takes away consumer rights that can't be waived, or limits liability that
    the law doesn't let us limit</strong>, such as liability for fraud.
  </p>

  <h2 id="law-and-disputes">12. Law and disputes</h2>
  <p>
    If something goes wrong, please email us first. Most problems can be fixed that way, and we ask for
    30 days to try before either of us files a claim. This doesn't stop anyone from seeking urgent court
    relief or meeting a legal deadline.
  </p>
  <p>
    These Terms are governed by the laws of {LEGAL_CONFIG.governingLaw}, and disputes go to the courts of
    {LEGAL_CONFIG.courtLocation}. If you're a consumer, you keep any right to the law and courts of the place
    where you live.
  </p>

  <h2 id="changes">13. Changes and the fine print</h2>
  <p>
    We may update these Terms. For a significant change, we'll post a notice in the app or email you before
    it takes effect. If you keep using {LEGAL_CONFIG.productName} after that date, the new Terms apply. If
    you don't agree, you can stop and ask us to delete your account.
  </p>
  <p>
    If part of these Terms can't be enforced, the rest still applies. If we don't enforce something right
    away, we haven't given up the right to. You can't transfer your account. We may transfer these Terms if
    someone else takes over the service, and we'll tell you if that happens.
  </p>

  <h2 id="contact">14. Contact</h2>
  <p class="legal-contact">
    {LEGAL_CONFIG.operatorLegalName}<br />
    {#if contactMailto}
      <a href={contactMailto}>{LEGAL_CONFIG.contactEmail}</a>
    {:else}
      {LEGAL_CONFIG.contactEmail}
    {/if}
  </p>
</article>
