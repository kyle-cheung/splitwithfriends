<script lang="ts">
  import { getAIProviderDisplayName, getContactMailto, LEGAL_CONFIG } from '../legal';

  interface Props {
    onNavigateTerms?: (hash?: string) => void;
  }

  let { onNavigateTerms }: Props = $props();

  const contactMailto = getContactMailto();
  const deleteMailto = getContactMailto('Delete my account');
  const aiProviderName = getAIProviderDisplayName();

  function handleTermsLink(e: MouseEvent, hash?: string): void {
    if (!onNavigateTerms) return;
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    e.preventDefault();
    onNavigateTerms(hash);
  }
</script>

<article class="legal-doc">
  <header class="legal-title-block">
    <h1>Privacy Policy</h1>
    <p class="legal-effective">Effective {LEGAL_CONFIG.effectiveDate}</p>
  </header>

  <p>
    This policy explains what {LEGAL_CONFIG.productName} collects, why, who can see it and how to have it
    deleted. {LEGAL_CONFIG.productName} is run by {LEGAL_CONFIG.operatorLegalName} ("we", "us"), which is
    responsible for your information. It covers the service at {LEGAL_CONFIG.domain}, not copies of the
    software hosted by other people.
  </p>

  <aside class="legal-summary" aria-label="Summary">
    <p class="legal-summary-title">The short version</p>
    <ul>
      {#if LEGAL_CONFIG.cloudflareWebAnalytics}
        <li>
          We don't sell your data or show ads. We count visits with Cloudflare Web Analytics, which uses no
          cookies and doesn't track you across sites.
        </li>
      {:else}
        <li>We don't sell your data, show ads or use analytics trackers.</li>
      {/if}
      <li>People in your groups can see what you add there, including your payout handle.</li>
      <li>
        Receipt photos you attach are stored by us; photos are sent to an AI provider only when you scan a
        receipt to itemize it.
      </li>
      <li>We use Google sign-in only to create your account and sign you in.</li>
      <li>If you sign up by email, Resend delivers your code and Cloudflare Turnstile checks for bots.</li>
      <li>To get a copy of your data or delete your account, email {LEGAL_CONFIG.contactEmail}.</li>
    </ul>
  </aside>

  <h2 id="what-we-collect">1. What we collect</h2>
  <p>
    <strong>Your account.</strong> Your name and email address. If you use a password, we store a bcrypt
    hash of it, not the password itself.
  </p>
  <p>
    <strong>Email signups you haven't finished.</strong> Until you enter the code we email you, we hold your
    name, email address, password hash, currency and any payout details you entered, plus a hash of the code.
    We also keep a short-lived record of when we sent codes to an address, to limit how many it gets. This
    applies even if someone else typed in your address.
  </p>
  <p>
    <strong>Google sign-in, if you use it.</strong> Your Google account ID, name and email address. If
    Google doesn't provide a display name, we use the part of your email address before <code>@</code>.
    See section 2.
  </p>
  <p>
    <strong>Payout details, if you add them.</strong> Your preferred method (Interac e-Transfer, Venmo,
    Zelle, Cash App or cash) and a handle, which may be an email address, phone number or username. We never
    ask for bank account numbers, card numbers or payment app passwords.
  </p>
  <p>
    <strong>Groups and expenses.</strong> Group names, member names, expense titles, dates, amounts,
    currencies, line items, who had what, balances, recorded repayments and notes.
  </p>
  <p>
    <strong>Receipts.</strong> Photos you attach to expenses or upload for scanning, and the details read
    from scanned receipts such as the merchant, date, items, tax, tip and total. A receipt can reveal more
    than you expect, including a location, part of a card number or a loyalty number.
    <strong>Cover anything you don't want your group or our AI provider to see.</strong>
    The web app re-encodes photos before upload and the server strips EXIF, GPS, and text metadata
    from uploaded JPEG and PNG files before saving them.
  </p>
  <p>
    <strong>API tokens, if you create them.</strong> The token's name, permissions, first few characters,
    creation date and last-used date. We store a hash of the token, not the token itself.
  </p>
  <p>
    <strong>Technical information.</strong> Our server logs record the type of request, the page or API
    path, the result, the size and the time taken. We remove invite and bill link tokens from those paths.
    Our own access logs don't record IP addresses. We do use your IP address briefly, in memory, to limit
    abuse. Our hosting provider also handles IP addresses in order to deliver the site, and may log them.
  </p>
  <p>
    <strong>People who don't have an account.</strong> Someone may add your name to a group or bill before
    you join, or your details may appear on a receipt. If that's you and you want it corrected or removed,
    email us.
  </p>
  <p>
    We use your camera only when you choose to take a receipt photo. We don't access your contacts or your
    device's location.
  </p>

  <h2 id="google-sign-in">2. Google sign-in</h2>
  <p>
    If you choose "Continue with Google", we ask Google for the <code>openid</code>, <code>email</code> and
    <code>profile</code> permissions. Here is what we do with what we receive:
  </p>
  <ul>
    <li>
      <strong>Access:</strong> We read your Google account ID, email address, whether Google has verified
      that address, and your name (falling back to the part of your email before <code>@</code> if Google
      doesn't return a name). The <code>profile</code> permission also makes your profile picture available,
      but we don't use or store it. We can't see your Google password, Gmail, contacts, calendar or Drive.
    </li>
    <li>
      <strong>Use:</strong> We use this information to create your account, sign you in, show your name and
      prevent account misuse. If you already have a {LEGAL_CONFIG.productName} account with the same verified
      email address, we link it and reset the old password, active sessions, API tokens and payout details
      for security.
    </li>
    <li>
      <strong>Storage:</strong> We store your Google account ID, email address and name. We don't keep the
      access or ID tokens that Google issues during sign-in.
    </li>
    <li>
      <strong>Sharing:</strong> Your name is visible to people in your groups and on bills you join. Our
      hosting provider stores the data for us. We don't otherwise share it, except where the law requires.
    </li>
    <li>
      <strong>Deletion:</strong> We delete it when you delete your account. You can also remove
      {LEGAL_CONFIG.productName}'s access in your
      <a href="https://myaccount.google.com/connections" target="_blank" rel="noopener noreferrer">Google Account</a>.
      That stops the connection but doesn't delete your {LEGAL_CONFIG.productName} account.
    </li>
  </ul>
  <p>
    We don't sell Google user data, use it for advertising or credit decisions, use it to train AI, or send
    it to our receipt-scanning provider.
  </p>
  <p>
    {LEGAL_CONFIG.productName}'s use and transfer to any other app of information received from Google APIs
    will adhere to the
    <a
      href="https://developers.google.com/terms/api-services-user-data-policy"
      target="_blank"
      rel="noopener noreferrer"
    >Google API Services User Data Policy</a>, including the Limited Use requirements.
  </p>

  <h2 id="how-we-use">3. How we use information</h2>
  <p>We use your information to:</p>
  <ul>
    <li>run the service: sign you in, split bills, read receipts, show balances and help people pay each other;</li>
    <li>keep it secure and prevent abuse;</li>
    <li>fix problems and answer your messages; and</li>
    <li>
      meet legal obligations and enforce our
      <a href="/terms" onclick={(e) => handleTermsLink(e)}>Terms</a>.
    </li>
  </ul>
  <p>We don't use your content to train AI models or build advertising profiles.</p>
  <p>
    The people who run {LEGAL_CONFIG.productName} can technically access stored data, because it is not
    end-to-end encrypted. We look at your content only when needed for support, security, maintenance or
    legal reasons.
  </p>

  <h2 id="who-can-see">4. Who can see what</h2>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Who</th>
          <th>What they can see</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><strong>Members of your group</strong></td>
          <td>
            The group's members, expenses, receipts (including group-scoped scans not yet attached to an
            expense, if someone has the receipt ID), balances and repayments, plus each member's name and
            payout details. They can edit shared expenses and get the invite link. They don't see your
            account email through the group, unless you also use it as your payout handle.
          </td>
        </tr>
        <tr>
          <td><strong>Anyone with an invite link</strong> (<code>/join/…</code>)</td>
          <td>
            Before joining: the group name, currencies, number of members, and names of places not yet
            claimed. After signing in and joining: everything a member can see, including past expenses.
          </td>
        </tr>
        <tr>
          <td><strong>Anyone with a bill link</strong> (<code>/e/…</code>), without signing in</td>
          <td>
            The bill's title, date, items, amounts, who paid, who had what, the group name, and the names
            of people in the group, including members who aren't on that bill. They can't see the receipt
            photo or anyone's payout details.
          </td>
        </tr>
        <tr>
          <td><strong>Earlier bill guests</strong>, who joined through a bill link before it made them members and haven't joined the group since</td>
          <td>
            All of the above for their bills, plus the receipt photo and the payer's payout details only.
            They can mark their own items. They can't see other members' payout details or the group's
            other expenses and balances.
          </td>
        </tr>
        <tr>
          <td><strong>Anyone who signs in and joins through a bill link</strong></td>
          <td>
            They become members of that group and can see everything a member can, including its other
            expenses and members.
          </td>
        </tr>
        <tr>
          <td><strong>Apps using your API token</strong></td>
          <td>Whatever the permissions you gave that token allow.</td>
        </tr>
      </tbody>
    </table>
  </div>
  <p>
    Links work for anyone who has them, and people can forward them. You can reset either kind of link in
    the app. Resetting either kind stops new people from using the old one, but doesn't remove people who
    already joined the group. Resetting a bill link does remove earlier bill guests' access to that bill.
    Resetting a link can't erase copies or screenshots someone already saved.
  </p>

  <h2 id="companies">5. Companies involved in running {LEGAL_CONFIG.productName}</h2>
  <p>We share information only as needed with these services:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Service</th>
          <th>Why</th>
          <th>What it receives</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><strong>Railway</strong></td>
          <td>Hosting, database storage and server logs</td>
          <td>All data stored in {LEGAL_CONFIG.productName}, plus connection data such as IP addresses</td>
        </tr>
        {#if LEGAL_CONFIG.cloudflareProxied || LEGAL_CONFIG.cloudflareWebAnalytics}
          <tr>
            <td><strong>Cloudflare</strong></td>
            <td>
              {#if LEGAL_CONFIG.cloudflareProxied && LEGAL_CONFIG.cloudflareWebAnalytics}
                Security, content delivery and cookieless visit statistics (Web Analytics)
              {:else if LEGAL_CONFIG.cloudflareProxied}
                Security and content delivery
              {:else}
                Cookieless visit statistics (Web Analytics)
              {/if}
            </td>
            <td>
              {#if LEGAL_CONFIG.cloudflareProxied && LEGAL_CONFIG.cloudflareWebAnalytics}
                All traffic to the site, including IP addresses; for statistics: page path (excluding
                invite and share links), referrer, browser/device type and country
              {:else if LEGAL_CONFIG.cloudflareProxied}
                All traffic to the site, including IP addresses
              {:else}
                Page path (excluding invite and share links), referrer, browser/device type and country
              {/if}
            </td>
          </tr>
        {/if}
        <tr>
          <td><strong>Cloudflare Turnstile</strong></td>
          <td>Checking for bots, only if you choose to sign up by email</td>
          <td>
            <p>
            Your IP address and browser and device signals. It runs on the page where you sign up, which can
            be an invite or bill link page, so it may also see that page's address. See Cloudflare's
            <a href="https://www.cloudflare.com/turnstile-privacy-policy/" target="_blank" rel="noopener noreferrer">Turnstile Privacy Addendum</a>.</p>
          </td>
        </tr>
        <tr>
          <td><strong>Resend</strong></td>
          <td>Emailing your signup code</td>
          <td>
            <p>
            Your email address and the message containing the code. See
            <a href="https://resend.com/legal/privacy-policy" target="_blank" rel="noopener noreferrer">Resend's Privacy Policy</a>.</p>
          </td>
        </tr>
        <tr>
          <td><strong>{aiProviderName}</strong></td>
          <td>Reading receipt photos</td>
          <td>The photo and our standard instructions. We don't attach your name, email address or group.</td>
        </tr>
        <tr>
          <td><strong>Google Sign-In</strong></td>
          <td>Signing you in, if you choose it</td>
          <td>The sign-in request, and what Google collects under its own privacy policy</td>
        </tr>
        <tr>
          <td><strong>Google Fonts</strong></td>
          <td>Displaying text</td>
          <td>
            Your IP address and browser details when a page loads. We tell your browser not to send the
            address of the page you're on.
          </td>
        </tr>
        <tr>
          <td><strong>jsDelivr, Cloudflare Pages and Frankfurter</strong></td>
          <td>Daily exchange rates</td>
          <td>A currency code and date, sent from our server. Nothing about you.</td>
        </tr>
      </tbody>
    </table>
  </div>

  <h3 id="receipt-scanning">More on receipt photos and scanning</h3>
  <p>
    Photos attached to an expense without itemizing are stored only by {LEGAL_CONFIG.productName} and are
    not sent to an AI provider. A photo is sent to an AI provider only when you choose to scan and itemize a
    receipt. Only one AI provider processes each scan. We use paid API services, and under their current
    terms the provider doesn't use your photos to train or improve its models. Providers may temporarily
    retain API requests for abuse and safety monitoring as described in their published terms:
    {#if LEGAL_CONFIG.activeAIProvider === 'gemini'}
      see the
      <a href="https://ai.google.dev/gemini-api/terms" target="_blank" rel="noopener noreferrer">Gemini API Terms</a>.
    {:else if LEGAL_CONFIG.activeAIProvider === 'openai'}
      see the
      <a href="https://openai.com/policies/api-data-usage-policies" target="_blank" rel="noopener noreferrer">OpenAI API Data Usage Policies</a>.
    {:else}
      see the
      <a href="https://ai.google.dev/gemini-api/terms" target="_blank" rel="noopener noreferrer">Gemini API Terms</a>
      and
      <a href="https://openai.com/policies/api-data-usage-policies" target="_blank" rel="noopener noreferrer">OpenAI API Data Usage Policies</a>.
    {/if}
    If you'd rather not use AI, attach the photo directly or enter the items by hand.
  </p>

  <p>
    <strong>Payment apps.</strong> If you tap a Venmo or Cash App link, that app receives the recipient's
    handle and, for US dollar amounts, the amount. Venmo also receives a note that includes your group name
    and may include the expense title. Check your Venmo privacy setting if you don't want others to see that
    note. The payment app's own privacy policy applies from there.
  </p>
  <p>
    <strong>Other times we may share information.</strong> We may disclose information if the law requires
    it, or if it is needed to protect someone's safety or rights. If {LEGAL_CONFIG.productName} is taken
    over by someone else, your information may move with it. We'd tell you first, and this policy would
    continue to apply until you were told otherwise.
  </p>
  <p>We don't sell personal information or share it for targeted advertising.</p>

  <h2 id="cookies">6. Cookies and browser storage</h2>
  <p>
    We use only what the app needs to work. There are no advertising or analytics cookies.{#if LEGAL_CONFIG.cloudflareWebAnalytics}{' '}Cloudflare
      Web Analytics sets no cookies or local storage.{/if}
  </p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Name</th>
          <th>Type</th>
          <th>What it does</th>
          <th>How long it lasts</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><code>swf_session</code></td>
          <td>Cookie</td>
          <td>Keeps you signed in. Page scripts can't read it.</td>
          <td>30 days, or until you sign out</td>
        </tr>
        <tr>
          <td><code>swf_oauth_state</code></td>
          <td>Cookie</td>
          <td>Protects Google sign-in and returns you to the right page. Page scripts can't read it.</td>
          <td>Up to 10 minutes</td>
        </tr>
        <tr>
          <td><code>swf_active_group_id</code></td>
          <td>Local storage</td>
          <td>Remembers which group you had open</td>
          <td>Until you sign out or clear your browser data</td>
        </tr>
        <tr>
          <td>Unfinished email signup</td>
          <td>Session storage</td>
          <td>
            Keeps the code step open if the page reloads. Holds your email address, a signup ID and code
            times, never your password.
          </td>
          <td>Until you finish or restart signup, or close the tab</td>
        </tr>
      </tbody>
    </table>
  </div>
  <p>If you block the cookies, sign-in won't work.</p>

  <h2 id="security">7. Security</h2>
  <p>
    We use encrypted connections (HTTPS), hash passwords and access tokens, check permissions on groups and
    receipts, limit repeated requests, and keep link tokens out of our access logs. No service is perfectly
    secure, and this is an early release. If a breach affects your information, we'll notify you and the
    authorities as the law requires.
  </p>

  <h2 id="retention">8. How long we keep things</h2>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Information</th>
          <th>How long</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><strong>Account and payout details</strong></td>
          <td>Until you delete your account. You can change or clear payout details at any time in Settings.</td>
        </tr>
        <tr>
          <td><strong>Unfinished email signups</strong></td>
          <td>They expire after 1 hour, and are deleted during cleanup when someone next signs up by email.</td>
        </tr>
        <tr>
          <td><strong>Record of codes sent to an address</strong></td>
          <td>Used for 1 hour to limit emails, then deleted during the same cleanup.</td>
        </tr>
        <tr>
          <td><strong>Groups, expenses and repayments</strong></td>
          <td>Until the group is deleted.</td>
        </tr>
        <tr>
          <td><strong>Deleted expenses</strong></td>
          <td>
            Hidden from the app right away, but kept in our database, along with any receipt photo, until
            the group is deleted or you ask us to erase them.
          </td>
        </tr>
        <tr>
          <td><strong>Receipt photos on an expense</strong></td>
          <td>As long as the expense. Removing or replacing a photo deletes the old one.</td>
        </tr>
        <tr>
          <td><strong>Unattached receipt uploads</strong></td>
          <td>
            Photos uploaded or scanned but never attached to an expense become eligible for deletion after
            24 hours, and are removed during later cleanup. If a direct scan fails before saving, we don't
            keep the photo; photos uploaded without scanning remain stored until attached, removed, or
            cleaned up after 24 hours.
          </td>
        </tr>
        <tr>
          <td><strong>Sign-in sessions</strong></td>
          <td>
            They stop working after 30 days or when you sign out. Some expired records may remain in our
            database until cleanup or your account is deleted.
          </td>
        </tr>
        <tr>
          <td><strong>API token records</strong></td>
          <td>Until you delete your account. Revoked tokens stop working immediately.</td>
        </tr>
        <tr>
          <td><strong>Retry records</strong> (saved responses that prevent duplicate expenses)</td>
          <td>Until cleanup or the related account is deleted.</td>
        </tr>
        <tr>
          <td><strong>IP addresses used for rate limiting</strong></td>
          <td>In memory only, usually about 10 minutes after your last request.</td>
        </tr>
        <tr>
          <td><strong>Server logs</strong></td>
          <td>{LEGAL_CONFIG.logRetention}, set by our hosting provider.</td>
        </tr>
        <tr>
          <td><strong>Backups</strong></td>
          <td>{LEGAL_CONFIG.backupRetention}, after which deleted data is gone from backups too.</td>
        </tr>
      </tbody>
    </table>
  </div>
  <p>
    We may keep specific information longer if the law requires it or if it is needed for a dispute or
    security investigation.
  </p>

  <h2 id="your-choices">9. Your choices, and deleting your account</h2>
  <p>
    <strong>In the app</strong> you can change your name and payout details, edit or delete expenses, reset
    links and revoke API tokens.
  </p>
  <p>
    <strong>To delete your account,</strong> email
    {#if deleteMailto}
      <a href={deleteMailto}>{LEGAL_CONFIG.contactEmail}</a>
    {:else}
      {LEGAL_CONFIG.contactEmail}
    {/if}
    from the address on your account with the subject "Delete my account". We'll confirm that it's you and
    finish within 30 days. Please don't include passwords, API tokens or share links in your email.
  </p>
  <ul>
    <li>
      <strong>We delete</strong> your email address, password hash, Google account link, payout details,
      sessions, API tokens and the receipt photos you uploaded.
    </li>
    <li><strong>We rename</strong> you to "Deleted member" in shared groups.</li>
    <li>
      <strong>We keep</strong> the shared expenses, amounts and repayments, so that other people's balances
      still add up. If you are the only person with an account in a group, we delete the whole group.
    </li>
  </ul>
  <p>
    Text that other people typed, such as an expense titled "Sam's birthday", may still mention you. Tell us
    and we'll review it.
  </p>
  <p><strong>To delete a group,</strong> its owner can use our API or email us.</p>
  <p>
    <strong>To get a copy of your data, or correct something you can't change yourself,</strong> email us.
    We'll never penalize you for making a privacy request.
  </p>
  <p>
    <strong>Depending on where you live,</strong> including Canada, the EEA, the UK and some US states, you
    may have legal rights to access, correct, delete, move, restrict or object to the use of your
    information, or to withdraw consent. Email us to use them. You can also complain to your local privacy
    regulator.
  </p>
  <p>
    If EEA or UK law applies, our legal bases are: performing our contract with you (running the service),
    legitimate interests (security, fixing problems, and handling details of people added by their friends),
    consent (where we ask for it), and legal obligations.
  </p>

  <h2 id="where-processed">10. Where data is processed</h2>
  <p>
    We store data in {LEGAL_CONFIG.hostingRegion}. Our providers may process it in the United States and
    other countries, whose privacy laws may differ from yours. Where the law requires safeguards for these
    transfers, we rely on recognized ones such as standard contractual clauses.
  </p>

  <h2 id="children">11. Children</h2>
  <p>
    {LEGAL_CONFIG.productName} is for people aged 18 and over. We don't knowingly collect information from
    anyone younger through an account. If you think a child has signed up or that their information has been
    added, email us and we'll delete it where appropriate.
  </p>

  <h2 id="changes">12. Changes to this policy</h2>
  <p>
    We'll update this page and its effective date when our practices change. For a significant change, we'll
    post a notice in the app or email you before it takes effect. If we want to use Google user data in a
    new way, we'll update this policy and ask for your consent first.
  </p>

  <h2 id="contact">13. Contact</h2>
  <p class="legal-contact">
    {LEGAL_CONFIG.operatorLegalName}<br />
    {#if contactMailto}
      <a href={contactMailto}>{LEGAL_CONFIG.contactEmail}</a>
    {:else}
      {LEGAL_CONFIG.contactEmail}
    {/if}
  </p>
</article>
