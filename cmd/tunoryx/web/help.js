'use strict';
(() => {
    const pages = {
        'Clients':'Inspect source IP profiles, traffic totals and access policies. An IP may represent several devices behind NAT.',
        'Overview':'Monitor the size of the verified exit pool, current connections and live traffic. Runtime counters restart with the service.',
        'Subscriptions':'Add and manage sources of proxy configurations. Fetching a source imports configurations; health checks determine whether they can carry traffic.',
        'Proxy Explorer':'Inspect individual configurations, filter by health or exit IP, and request new health or download measurements.',
        'Exit IP Pool':'Inspect verified public exit addresses rather than server addresses. Multiple configurations can lead to the same exit.',
        'Live Connections':'Inspect currently open tunnels, their last verified exits and actual transfer rates. Closing a tunnel interrupts its client.',
        'Adaptive Engine':'Inspect the checker budget, memory indicators and connection failures. These are operational estimates and counters, not hardware limits.',
        'Import configurations':'Paste configuration links or supported subscription content directly. Imported nodes still need health validation.',
        'Network Toolbox':'Run bounded diagnostic requests to inspect reachability, routing decisions or exit addresses. A successful TCP dial is not proof of application compatibility.',
        'Settings':'Configure primary access or switch to Advanced for listeners, profiles, rules, users and revisions. Changes apply only after the relevant save action.',
    };
    const sections = {
        'Client policy':'Set per-IP access and traffic limits. Zero means unlimited; group and existing user restrictions remain in effect.',
        'Traffic history':'Hourly and daily proxy tunnel traffic, grouped in the configured time zone. Historical coarse buckets may be estimated.',
        'Network access':'Configure the primary proxy and dashboard addresses and ports. Saved network settings apply after a service restart.',
        'Live network traffic':'Live rates are calculated from actual tunnel transfers. The chart contains samples collected during this browser session.',
        'Quick access':'Open the related page with a useful initial view; these shortcuts do not change proxy settings.',
        'Add subscription':'Register an HTTPS source and optionally give it a readable name. Keep private subscription links confidential.',
        'All configurations':'A paginated inventory of imported configurations, including those not yet verified or currently failed.',
        'Active tunnels':'Only current connections are shown. The exit address is the last verified IP, not a fresh verification for every destination.',
        'IP inventory':'Addresses are grouped by verified exit IP. Exclusive reservations and connections reduce the capacity available to new requests.',
        'Connection diagnostics':'Runtime failure counters help identify the stage that failed. A failed attempt can still be followed by successful failover.',
        'Resource policy':'The engine adjusts background checks using estimated network capacity, observed traffic and worker limits.',
        'Manual configuration import':'Import links or supported configuration content without a subscription. Do not paste secrets from sources you are not authorized to use.',
        'Routing policy':'Choose the primary listener’s default selection strategy. Custom profiles and matching rules can override it.',
        'Proxy access':'Manage authentication for the original proxy listener. Dashboard sign-in is independent and remains required.',
        'Client endpoint':'Use one of the listed addresses in a client on a reachable network. Loopback addresses work only on the host. Unauthenticated proxy access is restricted to private addresses.',
        'Proxy listeners':'Inspect active custom listeners and connection counts. All listeners use one shared exit pool.',
        'Custom listeners':'Create separate ports for different clients or policies. Changing or disabling an address can close its existing connections.',
        'Routing profiles':'Create reusable eligibility filters, ranking strategies and connection limits for listeners, users and rules.',
        'Profiles':'Add, duplicate or edit a profile. Save to apply; references must remain valid when removing a profile.',
        'Selection weights':'Relative priorities for quality-based ranking. All zero restores the built-in cost; modes such as Round Robin and Lowest latency use their own ranking.',
        'Ordered routing rules':'The first enabled matching rule wins. It can select a profile or reject the destination. Public-address validation cannot be bypassed.',
        'Rules':'Add and reorder matching conditions. The list order determines which matching rule takes precedence.',
        'Proxy users':'Manage custom listener accounts, their usage limits and profile overrides. Primary proxy credentials remain independent.',
        'Users':'Create or edit credentials and account limits. Existing passwords are not returned by the API.',
        'Exclusive IP leases':'Reserve a verified exit exclusively across the shared pool. Leases are held in memory and use the primary authenticated proxy.',
        'Health and recovery':'Control health checks, quarantine and retry timing. Verified exit IPs are required; failed configurations remain available for later rechecks.',
        'Resource governor':'Set worker and cache ceilings and choose a background testing policy. CPU and network budgets are estimates used for concurrency decisions.',
        'Subscription policies':'Set refresh and import preferences per source. Quality filters affect profiles that explicitly select the source; old imports are retained.',
        'Configuration management':'Export, import, reset or restore customization settings. Export excludes passwords and is not a database backup.',
        'Recent revisions':'Up to ten previous saved customization versions are retained locally. Restoring may restart custom listeners.',
        'Network toolbox':'Run tests against a selected route or configuration. The results describe the tested operation, not guaranteed future performance.',
        'Per-config speed test':'Open Proxy Explorer to measure a particular configuration’s download throughput with a bounded sample.',
    };
    const fields = {
        'Bind address':'The local address on which the service listens. Wildcard addresses expose all interfaces of the selected IP family. Changes apply after restarting.',
        'Display name':'A readable label for this item. Renaming does not change its internal ID or routing behavior.',
        'Enabled':'Allow this item to operate after saving. Disabling a listener stops it; disabling a rule or user prevents its use.',
        'Bind IPv4 address':'127.0.0.1 accepts local clients. A private LAN address accepts clients on that interface; 0.0.0.0 listens on all IPv4 interfaces. Unauthenticated listeners accept private client addresses only.',
        'Port':'The TCP port clients connect to. Choose an unused port from 1024 to 65535; collisions are checked when saving.',
        'Protocol':'Select which incoming proxy protocols this listener accepts. This does not change the upstream proxy protocol.',
        'Routing profile':'Choose a reusable profile that supplies the listener’s selection policy and eligibility filters.',
        'Require credentials':'Require a valid custom proxy user on this listener. Without authentication, only private client addresses are accepted.',
        'Allowed usernames':'Comma-separated custom user accounts allowed to authenticate here. Configure accounts in Proxy users.',
        'Combined bandwidth cap (Mbps)':'Application-level pacing for upload and download combined. Zero means unlimited. It is not a hardware interface speed limit.',
        'Maximum simultaneous connections':'Limit the number of concurrent connections admitted by this listener.',
        'Selection policy':'Determine how eligible, verified proxies are ranked for a new connection. All modes still respect filters and exclusive reservations.',
        'Connections per exit IP':'Maximum concurrent uses of a verified exit under this profile. Strict Unique always requires an exclusive exit.',
        'Idle timeout (seconds)':'Close a tunnel after this period without traffic in either direction. Longer values suit long-lived connections.',
        'Sticky duration (seconds)':'How long Sticky Client prefers a previously selected exit for the same identity. An unhealthy or unavailable exit can be replaced.',
        'Sticky identity':'Choose how a Sticky Client identity is derived. The setting is relevant to sticky routing only.',
        'IP reuse cooldown (seconds)':'After the final connection releases an IP, avoid selecting it again for this duration. Zero disables the cooldown; a large value may exhaust the eligible pool.',
        'Maximum latency (ms)':'Exclude configurations with measured latency above this limit. Zero means no limit. In a source policy this applies to source-scoped profiles.',
        'Minimum measured download (Mbps)':'Exclude configurations without a recent qualifying download sample. Zero disables this filter. A positive threshold may leave no eligible exits.',
        'Allowed proxy protocols':'Comma-separated upstream protocol names. Empty allows all supported protocols; this is independent of HTTP/SOCKS5 listener protocol.',
        'Allowed exit IPs / CIDRs':'Restrict selection to the listed verified public exits or CIDR ranges. Empty means no allow-list restriction.',
        'Blocked exit IPs / CIDRs':'Exclude listed exit addresses or CIDR ranges from this profile, even if they also appear in the allow list.',
        'Allowed subscription IDs':'Comma-separated source IDs. Only configurations belonging to selected sources are eligible. Empty does not restrict by source.',
        'Throughput':'Relative preference for high recent measured download throughput. Missing or stale measurements receive a neutral cost.',
        'Latency':'Relative preference for lower measured health-check latency. Latency is not throughput.',
        'Reliability':'Relative preference for a higher observed connection success rate. Unobserved configurations receive a neutral cost in weighted ranking.',
        'Stability':'Relative preference for lower variation in measured latency.',
        'Free capacity':'Relative preference for exits with fewer active uses relative to the profile limit.',
        'Freshness':'Relative preference for recently verified configurations; it does not mean a previously unused IP.',
        'Rule name':'A descriptive name for this rule. Matching depends on the type, value and listener scope, not the name.',
        'Match type':'Choose which part of the connection request is compared against the match value.',
        'Match value':'Enter the value required by the chosen type: domain, fragment, CIDR, port or username. Match all does not need a value.',
        'Listener scope':'Restrict this rule to one listener or apply it to all. Rules are evaluated in list order.',
        'Action':'Choose a profile to use when the rule matches, or reject the connection. A matching reject rule does not fall back to direct access.',
        'Username':'The custom proxy account name. Custom user accounts are independent of the dashboard.',
        'Password':'Set the custom account password. Leave blank for an existing account to preserve its password; new accounts need a password.',
        'Profile override':'Choose a profile that overrides the listener default. Leave empty to inherit the listener or global default; matching rules can still override it.',
        'Cumulative transfer quota (MiB)':'Limit total uploaded and downloaded bytes for this account. Zero means unlimited. Usage is persisted periodically, not on every byte.',
        'Maximum active connections':'Maximum concurrent tunnels allowed for this custom user across custom listeners.',
        'Expiry (UTC)':'UTC date and time after which the account can no longer authenticate. The calendar follows the dashboard language. Leave blank for no expiry.',
        'Access expiry':'Date and time in the configured time zone after which the account can no longer authenticate. Leave blank for no expiry.',
        'Preferred verified exit IP':'Request a specific free verified exit. Leave blank to let Tunoryx select one. Reservation can fail if no eligible exit is free.',
        'Lease lifetime (seconds)':'Duration of the exclusive in-memory reservation, from 30 seconds to 24 hours. Restarting the service clears leases.',
        'Exit IP probe URL':'HTTPS endpoint that returns a public IP as its response. Leave blank to use the startup configuration. An exit must pass validation before becoming eligible.',
        'Maximum verified latency (ms)':'Health checks above this latency are rejected. Zero disables the latency ceiling.',
        'Passive failure threshold':'Number of observed failures required for global quarantine. A failed destination can be blocked sooner; this is not the number of dial retries.',
        'Healthy recheck interval (s)':'Target interval between successful health verifications. Actual scheduling depends on resource availability.',
        'Health check timeout (s)':'Time budget for a single active health check. Slow checks may fail even when the server is reachable.',
        'Maximum dial timeout (s)':'Upper bound for an individual connection attempt. The overall connection budget can further limit attempts.',
        'Failover attempts':'Maximum candidate attempts before returning an error. Existing data streams are not transparently moved to another exit.',
        'Maximum retry backoff (s)':'Upper limit for the delay between retries of failed configurations. Backoff avoids repeatedly testing broken nodes.',
        'Passive failure quarantine':'Use failures observed during actual connections to quarantine suspect nodes. Active verification remains required.',
        'Automatic throughput sampling':'Allow bounded download samples for selected healthy configurations. Background resources and idle admission still apply.',
        'Operating mode':'Choose how the background checker adapts to available resources. The configured worker ceiling remains relevant.',
        'Outbound cache capacity':'Target number of reusable sing-box outbounds retained. Active outbounds cannot be evicted until released.',
        'CPU concurrency budget (%)':'Heuristic worker ceiling relative to CPU concurrency. It does not measure or enforce actual CPU utilization.',
        'Maximum checkers':'Upper limit on simultaneously running health checks. Adaptive controls may choose fewer workers or pause them.',
        'Background bandwidth budget (%)':'Share of estimated capacity used to guide background concurrency. It is not a strict network traffic shaper.',
        'Internet capacity override (Mbps)':'Supply a capacity estimate for the governor. Zero uses automatic calibration; this does not increase physical link speed.',
        'Pause health and speed tests':'Pause background checks and speed tests. Existing client tunnels remain separate; a long pause can leave fewer freshly verified exits.',
        'Automatic refresh':'Allow scheduled fetching of this subscription. Manual refresh remains a separate action.',
        'Refresh interval (minutes)':'Target time between scheduled source fetches. This is separate from proxy health-check intervals.',
        'Fetch priority':'Relative priority when selecting subscriptions for refresh. It does not directly increase a node’s routing score.',
        'Maximum imported configs':'Limit configurations accepted on future source refreshes. Zero means unlimited; existing imported nodes are retained.',
        'Allowed protocols':'Comma-separated upstream protocol names accepted on future imports and in source-scoped routing. Empty allows all supported protocols.',
        'Minimum speed (Mbps)':'Minimum recent measured download speed in profiles explicitly scoped to this subscription. Zero disables this filter.',
        'Minimum observed success (%)':'Minimum observed real-traffic success rate for source-scoped profiles. A positive threshold excludes configurations with no observations.',
        'Tags':'Comma-separated organizational labels saved with this subscription. Tags alone do not change routing behavior.',
        'Custom User-Agent':'Optional User-Agent header for future subscription fetches. Do not place passwords or access tokens here.',
        'Test':'Select a diagnostic operation. Each test verifies a different layer of the connection.',
        'Destination':'Enter a hostname for DNS, or host:port for TCP and HTTPS. Exit IP lookup uses the configured probe. Telegram TCP requires a DC address.',
        'Listener':'Choose the listener whose routing policy is used for the diagnostic. This is a server-side test, not a login to its listening socket.',
        'Simulated username (rule tester)':'Supply a username for testing routing-rule matching. This does not authenticate as that account.',
        'Specific configuration ID':'Optionally restrict the diagnostic to a particular configuration using its full ID from Proxy Explorer.',
        'Parallel TCP attempts':'Number of simultaneous attempts in the rotation diagnostic, between one and eight. It is ignored by other test types.',
        'Require proxy authentication':'Require credentials for the original HTTP and SOCKS5 listener. Disabling authentication permits local connections without credentials and disables dedicated lease usernames.',
        'Proxy username':'Username accepted by the original proxy listener. It is separate from custom listener users and dashboard sign-in.',
        'New proxy password':'Replace the original proxy password. Leave blank to keep the saved password.',
        'Setup code':'Read the one-time code from data/setup-code on the server. It cannot be retrieved from the browser.',
        'Dashboard username':'The administrator account name. It is independent of proxy usernames.',
        'Dashboard password':'The password you choose for the administrator account. Proxy credentials remain independent.',
        'HTTPS subscription URL':'The HTTPS endpoint containing subscription data. Keep private access URLs confidential.',
        'Optional display name':'Optional readable source name. If empty, the source can be displayed by its host.',
        'Search IP, server, protocol or ID':'Search the current configuration scope. Press Enter or Search to apply the query.',
        'Paste proxy links, subscription content or JSON':'Paste supported configuration content. Importing does not automatically verify health.',
        'Status filter':'Choose which configuration state to show. Active filters by current use rather than the last test result.',
    };
    const options = {
        'Selection policy':{balanced:'Rank by quality with a penalty for busy exits.',sticky:'Prefer the last eligible exit for this client identity; otherwise use balanced selection.',unique:'Reserve one exit exclusively for each active connection across the pool.',fastest:'Rank by combined quality cost without the extra balanced load penalty; not a pure speed sort.',rotate:'Prefer the least recently selected exit IP.',shared:'Share healthy exits with a smaller load penalty than Balanced.',latency:'Prefer the lowest measured health-check latency.',reliable:'Prefer the strongest observed success rate, using latency to break close scores.', 'least-connections':'Prefer the fewest current connections on an exit.',random:'Randomly select among eligible configurations.', 'weighted-random':'Random selection biased toward lower quality cost.'},
        'Protocol':{mixed:'Accept HTTP proxy, CONNECT and SOCKS5 on this port.',http:'Accept HTTP proxy and CONNECT only.',socks5:'Accept SOCKS5 TCP connections only; UDP forwarding is not implemented.'},
        'Sticky identity':{'':'Use automatic identity selection.',client:'Group by client address. Clients behind the same address can share affinity.',username:'Prefer the authenticated username as identity.'},
        'Match type':{domain:'Match the entire destination hostname.',suffix:'Match the domain itself or a subdomain.',keyword:'Match a substring of the hostname.',cidr:'Match a literal destination IP within a CIDR range.', 'client-cidr':'Match the client address within a CIDR range.',port:'Match the destination port number.',username:'Match the supplied username.',all:'Match every request within the listener scope; place catch-all rules last.'},
        'Operating mode':{auto:'Adapt checker concurrency to the estimated resources and active user traffic.',eco:'Conserve resources with a smaller checker budget.',turbo:'Start from the configured worker ceiling, then apply CPU and network limits.',manual:'Start from the configured worker ceiling, then apply CPU and network limits. Currently the same checker calculation as Turbo.',idle:'Run background checks only when the engine is idle.'},
        'Test':{tcp:'Attempt a TCP connection through the selected policy.',dns:'Resolve the supplied hostname using the host resolver and public-address checks.',rule:'Evaluate the matching rule and selected policy without dialing.',https:'Perform TLS and HTTP checks through the selected route.',ip:'Request the configured exit probe through the selected route.',telegram:'Attempt TCP to the supplied Telegram data center address; not an MTProto session.',rotation:'Open several concurrent TCP connections and compare selected exits.'},
        'Status filter':{'':'Show all configuration states.',healthy:'Show configurations with successful health status.',active:'Show configurations currently carrying connections.',pending:'Show configurations awaiting validation.',checking:'Show configurations currently being checked.',failed:'Show configurations whose health checks failed.'},
    };
    const actions = {
        'View connected IPs':'Open Live Connections to inspect current tunnel exit addresses.', 'Browse healthy proxies':'Open Proxy Explorer with the Healthy filter selected.', 'Manage subscriptions':'Open the source management page.',
        'Add':'Register the subscription using the URL and optional name.', '＋ Add':'Create a draft item in this section. Complete its fields and save to apply.', 'Details':'Open the source’s statistics and management actions.', 'Configs':'Open the configurations associated with this source or exit IP.', 'Browse configurations':'Open the configuration list scoped to this subscription.', 'Refresh source':'Queue a fresh fetch of this source; imported nodes are health-checked separately.', 'Refresh all':'Queue refreshes for enabled subscriptions.', 'Enable source':'Resume this source for future fetching.', 'Disable source':'Stop future source fetching; existing imported configurations are retained.', 'Remove source':'Remove the source registration. Previously imported configurations are retained.', 'Rename':'Change the source’s display name without changing its URL.',
        'Search':'Apply the current search text and return to the first result page.', 'Refresh':'Reload the current view from the server; does not trigger a health test.', 'Clear scope':'Remove the source or exit-IP scope and return to the full inventory.', 'Previous':'Load the previous page of records.', 'Next':'Load the next page of records.', 'Retest':'Queue a health and exit-IP check for this configuration.', 'Speed test':'Request a bounded download measurement through this configuration. Background admission limits can reject the request.', 'Test download speed':'Measure download throughput for this configuration; this is not a live client transfer rate.', 'Disconnect':'Close this specific active tunnel. Its client must reconnect to continue.', 'Import':'Submit the pasted configurations for parsing, deduplication and later validation.',
        'Save routing':'Apply the primary routing mode to new connections. Existing tunnels stay open.', 'Save changes':'Validate and persist the current settings. Listener address changes or disabling a listener can close its tunnels.', 'Discard':'Reload the saved settings and abandon unsaved edits.', 'Validate':'Check the customization schema and references without saving. Port availability is checked at save time.', 'Simple':'Show the essential settings sections; some advanced controls are hidden.', 'Advanced':'Show all available customization sections, including rules, users, leases and revisions.',
        'Remove':'Remove the draft item. Save to apply; references must be corrected before the change is accepted.', 'Duplicate profile':'Create a draft copy of this profile with a new ID.', 'Move up':'Move this rule earlier in matching order. Save to apply.', 'Move down':'Move this rule later in matching order. Save to apply.', 'Reset usage':'Clear the selected user’s cumulative usage and quota accounting.', 'Reserve IP':'Create an exclusive lease for a free verified exit. Use the primary proxy username plus the returned lease ID.', 'Renew':'Extend this lease using the currently entered lifetime.', 'Release':'Release this exclusive reservation; the exit becomes eligible subject to active uses and health.', 'Export JSON':'Export a redacted draft of customization settings. Passwords and database contents are not included.', 'Import JSON':'Read customization settings from a JSON file and apply after confirmation. New user passwords must be supplied.', 'Reset customization':'Restore default customization settings; primary access and subscriptions remain separate. Custom listeners may stop.', 'Restore':'Apply this saved revision as a new revision. Custom listeners may restart.', 'Run diagnostic':'Run the selected server-side diagnostic and display its result. This can consume network resources.', 'Open Proxy Explorer':'Navigate to individual configurations and their speed test actions.', 'Close':'Dismiss the current details window without modifying configuration.', 'Sign out':'End the current dashboard session. Proxy tunnels are independent.', 'Sign in':'Authenticate to the control center using your administrator username and password.',
    };
    const stats = {
        'Unique healthy IPs':'Count of distinct verified healthy public exit addresses.', 'Unique IPs':'Distinct verified exit IPs in this scope, not the number of configurations.', 'Verified unique':'Distinct verified healthy exit addresses.', 'Available IPs':'Verified exits currently available for an exclusive connection.', 'Available':'Exits currently free for allocation.', 'Active connections':'Number of currently open tracked tunnels in this scope.', 'Connected':'Number of current tracked tunnels.', 'Connections':'Number of active tunnels using this configuration.', 'Reserved leases':'Number of dedicated exit leases.', 'Dedicated leases':'Number of dedicated exit leases held in the shared pool.', 'Active reservations':'Current IP reservations or uses reported by the engine.', 'Configurations':'Imported configurations known to the engine.', 'Configs':'Number of configurations in this scope.', 'Healthy':'Configurations with successful health validation.', 'Failed':'Configurations marked failed by health validation.', 'Pending':'Configurations waiting for validation.', 'Checking':'Configurations undergoing health checks.', 'Unsupported imports':'Imported entries the parser or engine could not support.', 'Unsupported':'Entries not supported during import.',
        'Download':'Incoming user tunnel transfer rate, not estimated maximum capacity.', 'Upload':'Outgoing user tunnel transfer rate.', 'Live download':'Observed download transfer rate over active tunnels.', 'Live upload':'Observed upload transfer rate over active tunnels.', 'Live DL':'Observed download transfer rate over active tunnels.', 'Live UL':'Observed upload transfer rate over active tunnels.', 'Downloaded (runtime)':'Downloaded bytes counted since the service started.', 'Uploaded (runtime)':'Uploaded bytes counted since the service started.', 'Transferred':'Total uploaded and downloaded bytes for this tunnel.', 'Measured download':'Last recorded bounded download sample. Not tested means no sample exists.', 'Measured DL':'Last recorded download throughput sample, not live traffic.', 'Latency':'Elapsed health-check time; not a bandwidth measurement.', 'Best latency':'Lowest recorded health-check latency among configurations for this exit.', 'Average latency':'Mean latency over the available source latency samples.', 'Average measured download':'Mean of recorded download samples for this source, not all configurations.', 'Speed sample':'Payload size used for the last throughput measurement.', 'Speed samples':'Number of configurations with a recorded source throughput sample.', 'Last speed test':'Timestamp of the last throughput measurement.', 'Real traffic success (EWMA)':'Exponentially weighted success estimate from observed connection outcomes. Recent outcomes have greater influence.', 'Traffic observations':'Number of real-traffic outcomes observed for the configuration.',
        'Estimated internet':'Calibrated download capacity estimate, not guaranteed line speed.', 'Measured capacity':'Calibrated download capacity estimate.', 'Active checks':'Health checks currently running.', 'Active checkers':'Health checks currently running.', 'Effective check limit':'Current adaptive ceiling for concurrent checks.', 'Effective limit':'Current adaptive ceiling for concurrent checks.', 'Go heap':'Memory allocated on the Go heap; not total process RAM.', 'Goroutines':'Number of Go goroutines currently reported by the runtime.', 'Routing':'Current primary routing mode; custom listeners can use different profiles.', 'Dial failures':'Failed connection attempts; later failover may still succeed.', 'Early response failures':'Connections with a failure or timeout before an initial response was observed.', 'No eligible exit':'Requests for which the engine could not select an eligible verified exit.', 'Destination resolution failures':'Failed destination resolution or public-address validation attempts.', 'Outbound capacity failures':'Attempts prevented by outbound resource capacity.',
        'Exit IP':'Last verified public egress address, not necessarily the upstream server address.', 'Config':'Configuration identifier; open it to inspect details.', 'ID':'Internal identifier used for references.', 'Host':'Subscription source host, without the private subscription URL.', 'Server':'Upstream server address and port, which can differ from the exit IP.', 'Protocol':'Upstream protocol, or the incoming tunnel type where shown together.', 'Transport':'Transport used by the upstream configuration.', 'TLS':'Whether the configuration enables TLS.', 'REALITY':'Whether the configuration uses REALITY.', 'State':'Current source, listener or exit status in this table.', 'Status':'Latest configuration health state; quarantine can temporarily prevent selection.', 'Active':'Current active uses or connections for this record.', 'Address':'Address and port on which the listener accepts clients.', 'Name':'Display label for the record.', 'Username':'Proxy user identity associated with the record.', 'Listener':'Incoming listener that accepted the tunnel.', 'Client':'Source address of the connected client.', 'Destination':'Destination requested by the client.', 'Duration':'Elapsed time since this tunnel opened.', 'Downloaded':'Cumulative received data for the account.', 'Uploaded':'Cumulative sent data for the account.', 'New configs':'Newly imported configurations from the most recent source result.', 'Already known':'Configurations already known during import.', 'Last refresh':'Most recent source refresh timestamp.', 'Last update':'Most recent source state update timestamp.', 'Message':'Latest source processing message.', 'Failures':'Recorded configuration health failures.', 'Last verification':'Timestamp of the last successful exit verification.', 'Next check':'Scheduled next health-check time.', 'Lease ID':'Identifier used with the authenticated primary proxy username to select this lease.', 'Expires':'Time when the reservation expires.', 'Revision':'Version of the customization settings.', 'Saved':'Timestamp when this revision was archived.', 'Profiles':'Number of routing profiles in the customization settings.', 'Listeners':'Number of custom listeners in the settings.', 'Users':'Number of custom proxy users in the settings.', 'Rules':'Number of ordered routing rules in the settings.', 'Listen address':'Local address and port of the original proxy listener.', 'Subscriptions':'Sources associated with this configuration. Manual imports may have no source.', 'Protocols':'Incoming proxy protocols supported by the original listener.', 'Dashboard authentication':'Dashboard sign-in remains required independently of proxy authentication.', 'Action':'Operate on this record using the available buttons. Each button has its own help.'
    };
    const guidedActions = new Set(['Refresh source','Refresh all','Enable source','Disable source','Remove source','Retest','Speed test','Test download speed','Disconnect','Import','Save routing','Save changes','Reset usage','Reserve IP','Renew','Release','Export JSON','Import JSON','Reset customization','Restore','Run diagnostic']);
    const controls = new WeakSet();
    let modal, activeTrigger, scheduled=false;
    const pending = new Set();
    function make(tag, text, cls) {
        const node=document.createElement(tag);
        if(text!==undefined)node.textContent=text;
        if(cls)node.className=cls;
        return node;
    }
    function optionText(title, value) {
        if(options[title]?.[value]!==undefined)return options[title][value];
        if(title==='Action')return value==='reject'?'Reject matching requests.':'Use this profile for matching requests.';
        if(title==='Listener'||title==='Listener scope')return value===''?'Apply to all listeners.':value==='primary'?'Use the original proxy listener.':'Use this custom listener.';
        if(title==='Routing profile'||title==='Profile override')return value===''?'Inherit the listener or primary default.':'Use the selected profile and its filters.';
        return '';
    }
    function selectInfo(title, select) {
        return Array.from(select.options, o=>[o.textContent,optionText(title,o.value)]).filter(x=>x[1]);
    }
    function open(trigger,title,description,select) {
        if(!modal){
            modal=make('dialog',undefined,'help-dialog');modal.id='contextual-help';modal.setAttribute('aria-labelledby','help-title');modal.setAttribute('aria-describedby','help-description');
            modal.addEventListener('close',()=>{if(activeTrigger?.isConnected){activeTrigger.setAttribute('aria-expanded','false');activeTrigger.focus({preventScroll:true})}activeTrigger=null});
            modal.addEventListener('click',e=>{if(e.target===modal){const r=modal.getBoundingClientRect();if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)modal.close()}});
        }
        const host=trigger.closest('dialog')||document.body;
        host.append(modal);
        const header=make('div',undefined,'help-dialog-header'), identity=make('div',undefined,'help-identity');
        const kicker=make('span','TUNORYX / QUICK GUIDE','help-kicker'), h=make('h2',title);h.id='help-title';identity.append(kicker,h);
        const close=make('button','×','help-close');close.type='button';close.setAttribute('aria-label','Close guide');close.addEventListener('click',()=>modal.close());header.append(identity,close);
        const descriptionNode=make('p',description,'help-description');descriptionNode.id='help-description';
        modal.replaceChildren(header,descriptionNode);
        if(select?.tagName==='INPUT'&&select.type==='number'&&(select.min!==''||select.max!=='')){const bounds=[];if(select.min!=='')bounds.push('Minimum '+select.min);if(select.max!=='')bounds.push('Maximum '+select.max);modal.append(make('p',bounds.join(' · '),'help-bounds'))}
        if(select?.tagName==='SELECT'){const items=selectInfo(title==='Routing policy'?'Selection policy':title,select);if(items.length){const list=make('dl',undefined,'help-options');for(const [name,info] of items){list.append(make('dt',name),make('dd',info))}modal.append(make('h3',`Available options (${items.length})`,'help-option-heading'),list)}}
        activeTrigger=trigger;trigger.setAttribute('aria-expanded','true');modal.showModal();close.focus();
    }
    function trigger(title,description,select) {
        const b=make('button',undefined,'help-trigger');b.type='button';b.setAttribute('aria-label','Help: '+title);b.setAttribute('aria-haspopup','dialog');b.setAttribute('aria-controls','contextual-help');b.setAttribute('aria-expanded','false');
        b.addEventListener('click',e=>{e.preventDefault();e.stopPropagation();open(b,title,description,select)});return b;
    }
    function inline(node,title,description,select) {
        if(!description||node.querySelector(':scope > .help-trigger'))return;
        node.classList.add('help-inline');node.append(trigger(title,description,select));
    }
    function adjacent(node,title,description,select,cls='help-action') {
        if(!description||controls.has(node))return;
        controls.add(node);const wrapper=make('span',undefined,cls);node.before(wrapper);wrapper.append(node,trigger(title,description,select));
    }
    function textOf(node){return (window.TunoryxI18n?.rawText(node)??node.textContent).trim()}
    function decorate(root) {
        if(!(root instanceof Element)||root.closest('.help-dialog,.help-trigger'))return;
        const all=(selector)=>[...(root.matches(selector)?[root]:[]),...root.querySelectorAll(selector)];
        for(const h of all('h1,h2,h3')){
            const title=textOf(h);let desc=pages[title]||sections[title];
            if(h.id==='detail-title')desc='Inspect this record’s measurements, metadata and available actions. Measurements are snapshots, not guaranteed future performance.';
            if(!desc&&h.matches('.source-grid h2'))desc='This source’s import and health progress. The bar counts configurations with a healthy or failed result.';
            if(!desc&&h.closest('#content')&&(/^(Subscription |Exit IP )/.test(title)))desc='This inventory is scoped to the selected subscription or exit IP. Clear scope to return to all configurations.';
            if(desc)h.setAttribute('aria-label',title);inline(h,title,desc);
        }
        for(const span of all('.tile > span, th, .kv dt')){const title=textOf(span);inline(span,title,stats[title])}
        for(const field of all('.custom-field')){
            const label=field.querySelector('.field-label'),input=field.querySelector('select[aria-hidden=true]')||field.querySelector('input,select');if(!label||!input)continue;
            const title=textOf(label);adjacent(label,title,fields[title],input,'help-label');
        }
        for(const label of all('label:not(.field-label):not(.custom-field)')){
            if(label.closest('.custom-field'))continue;
            const title=textOf(label);if(label.classList.contains('settings-toggle')){adjacent(label,title,fields[title],null,'help-toggle');continue}
            if(label.htmlFor&&label.htmlFor!=='username')adjacent(label,title,fields[title],null,'help-label');
        }
        for(const input of all('input[placeholder],textarea[placeholder]')){
            if(input.closest('.custom-field,.settings-fields'))continue;
            const title=window.TunoryxI18n?.rawAttr(input,"placeholder")??input.placeholder;if(fields[title]){if(!input.labels?.length)input.setAttribute('aria-label',title);adjacent(input,title,fields[title],null,'help-input')}
        }
        for(const select of all('select')){
            if(select.closest('.custom-field,.client-field,.client-toolbar,.client-history')||select.matches('[data-language-picker],[data-no-help]'))continue;
            const routing=Array.from(select.options).some(o=>o.value==='balanced');const title=routing?'Selection policy':'Status filter';select.setAttribute('aria-label',title);adjacent(select,title,fields[title],select,'help-input');
        }
        for(const b of all('button:not(.help-trigger):not(.help-close)')){
            if(b.closest('#nav,.custom-menu,.help-dialog'))continue;
            const title=textOf(b);if(!guidedActions.has(title))continue;const desc=title==='Save changes'&&b.closest('.panel')?.querySelector('#proxy-auth-enabled')?'Apply the primary proxy credentials and authentication requirement to new connections. Existing tunnels remain open.':actions[title];
            adjacent(b,title,desc);
        }
        for(const mode of all('.mode-switch'))inline(mode,'Settings modes','Simple shows essential settings. Advanced exposes rules, users, leases, revisions and selection weights. Switching modes can discard unsaved changes.');
        for(const b of all('.custom-menu > button')){
            const strong=b.querySelector('strong');const title=strong?textOf(strong):'';const map={General:'Proxy access',Listeners:'Proxy listeners','Routing profiles':'Routing profiles','Routing rules':'Ordered routing rules','Proxy users':'Proxy users','IP leases':'Exclusive IP leases','Health checks':'Health and recovery','Resource governor':'Resource governor',Subscriptions:'Subscription policies',Configuration:'Configuration management'};
            if(title) b.setAttribute('title',sections[map[title]]||pages[title]||title);
        }
    }
    function enqueue(node){if(node instanceof Element)pending.add(node);if(!scheduled){scheduled=true;queueMicrotask(()=>{scheduled=false;const nodes=Array.from(pending);pending.clear();for(const n of nodes)if(n.isConnected)decorate(n)})}}
    window.TunoryxHelp={get isOpen(){return !!modal?.open},fields,options,actions,stats,sections,pages};
    document.addEventListener('DOMContentLoaded',()=>{
        decorate(document.body);
        new MutationObserver(records=>{for(const r of records){if(r.target instanceof Element&&r.target.matches('h1,h2,h3'))enqueue(r.target);for(const n of r.addedNodes)if(n instanceof Element&&!n.matches('.help-trigger,.help-dialog,.help-action,.help-input,.help-toggle,.help-label'))enqueue(n)}}).observe(document.body,{childList:true,subtree:true});
    });
})();
