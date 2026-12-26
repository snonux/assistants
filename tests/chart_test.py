"""Render checks for deploy/helm/assistants (needs helm and PyYAML)."""
import subprocess
import unittest
from pathlib import Path

import yaml

CHART = Path(__file__).resolve().parent.parent / 'deploy' / 'helm' / 'assistants'


def render_all(*sets, secret=True, release='rel'):
    """Every rendered document, in order."""
    args = ['helm', 'template', release, str(CHART), '--namespace', 'ns']
    if secret:
        args += ['--set', 'secret.existingSecret=keys']
    for item in sets:
        args += ['--set', item]
    out = subprocess.run(args, check=True, capture_output=True, text=True).stdout
    return [d for d in yaml.safe_load_all(out) if d]


def render(*sets):
    """The rendered documents by kind (the last one of a kind wins)."""
    return {d['kind']: d for d in render_all(*sets)}


def containers(docs):
    pod = docs['Deployment']['spec']['template']['spec']
    return pod, {c['name']: c for c in pod['containers']}


class Chart(unittest.TestCase):
    def test_journal_and_sync_are_server_only(self):
        opts = ['journal.existingClaim=private', 'journal.peer=https://peer.example.org:9443',
                'journal.peerName=peer.example.org', 'journal.tlsSecret=pair']
        opts.append('journal.autoModel=example/model')
        docs = render(*opts, 'journal.peerCIDR=192.0.2.1/32', 'networkPolicy.enabled=true')
        pod, cs = containers(docs)
        for name in ('journal', 'sync-tls'):
            self.assertIn(name, [v['name'] for v in pod['volumes']])
            self.assertIn(name, [m['name'] for m in cs['server']['volumeMounts']])
            self.assertNotIn(name, [m['name'] for m in cs['agent']['volumeMounts']])
        self.assertNotIn('ASSISTANTS_SYNC', str(cs['agent']))
        self.assertIn('ASSISTANTS_SYNC_PEER', str(cs['server']))
        self.assertIn('ASSISTANTS_SYNC_AUTO_MODEL', str(cs['server']))
        self.assertNotIn("ASSISTANTS_SYNC_MAIL", str(cs["server"]))
        with self.assertRaises(subprocess.CalledProcessError):
            render(*opts, "journal.mailRelay=true")
        _, relay = containers(render(*opts, "journal.full=true", "journal.mailRelay=true",
                                     "journal.peerCIDR=192.0.2.1/32"))
        self.assertIn("ASSISTANTS_SYNC_MAIL", str(relay["server"]))
        self.assertNotIn("ASSISTANTS_SYNC_MAIL", str(relay["agent"]))
        with self.assertRaises(subprocess.CalledProcessError):
            render(*opts, 'journal.reviewModel=example/model', 'journal.peerCIDR=192.0.2.1/32')
        self.assertIn('192.0.2.1/32', str(docs['NetworkPolicy']))
        with self.assertRaises(subprocess.CalledProcessError):
            render(*opts, 'networkPolicy.enabled=true', 'journal.peerCIDR=192.0.2.0/24')


    def test_boolean_release_name_stays_a_string(self):
        docs = render_all('browser.enabled=true', 'ingress.enabled=true',
                          'ingress.hosts[0]=a.example.org', release='true')
        for doc in docs:
            meta = doc['metadata']
            with self.subTest(kind=doc['kind'], name=meta['name']):
                self.assertIsInstance(meta['name'], str)
                self.assertEqual(meta['labels']['app.kubernetes.io/instance'], 'true')
        services = {d['metadata']['name'] for d in docs if d['kind'] == 'Service'}
        self.assertEqual(services, {'true', 'true-browser'})
        ingress = next(d for d in docs if d['kind'] == 'Ingress')
        backend = ingress['spec']['rules'][0]['http']['paths'][0]['backend']
        self.assertEqual(backend['service']['name'], 'true')

    def test_secret_is_required(self):
        with self.assertRaises(subprocess.CalledProcessError):
            render_all(secret=False)

    def test_only_the_server_gets_the_secret(self):
        pod, c = containers(render())
        self.assertIs(pod['automountServiceAccountToken'], False)
        names = {e['name'] for e in c['server']['env']}
        self.assertLessEqual({'ASSISTANTS_TOKEN', 'OLLAMA_API_KEY', 'OPENROUTER_API_KEY'}, names)
        # The agent container: no env from the Secret, no Secret volume.
        self.assertNotIn('secretKeyRef', yaml.safe_dump(c['agent']))
        self.assertNotIn('envFrom', c['agent'])
        self.assertFalse([v for v in pod['volumes'] if 'secret' in v])

    def test_the_server_has_no_privileges(self):
        _, c = containers(render())
        ctx = c['server']['securityContext']
        self.assertEqual(ctx['runAsUser'], 1001)
        self.assertIs(ctx['allowPrivilegeEscalation'], False)
        self.assertIs(ctx['runAsNonRoot'], True)
        self.assertEqual(ctx['capabilities'], {'drop': ['ALL']})

    def test_the_agent_can_switch_users_and_nothing_else(self):
        # One Linux user per bot: the runner starts as uid 0 with the two
        # capabilities that let it start a process as another user, and
        # no other; it never gains more, and neither does a bot.
        pod, c = containers(render())
        ctx = c['agent']['securityContext']
        self.assertEqual(ctx['runAsUser'], 0)
        self.assertIs(ctx['allowPrivilegeEscalation'], False)
        self.assertEqual(ctx['capabilities'], {'drop': ['ALL'], 'add': ['SETUID', 'SETGID']})
        self.assertNotIn('privileged', ctx)
        self.assertEqual(pod['securityContext']['seccompProfile'], {'type': 'RuntimeDefault'})
        self.assertNotIn('ASSISTANTS_BOT_USERS', yaml.safe_dump(c['agent']))
        # The server reads the bots' directories through this group.
        self.assertEqual(pod['securityContext']['supplementalGroups'], [1000])

    def test_without_bot_users_the_agent_is_one_uid_and_says_so(self):
        _, c = containers(render('botUsers.enabled=false', 'timezone=Europe/Sofia'))
        ctx = c['agent']['securityContext']
        self.assertEqual(ctx['runAsUser'], 1000)
        self.assertIs(ctx['runAsNonRoot'], True)
        self.assertIs(ctx['allowPrivilegeEscalation'], False)
        self.assertEqual(ctx['capabilities'], {'drop': ['ALL']})
        self.assertEqual(c['agent']['env'], [{'name': 'TZ', 'value': 'Europe/Sofia'},
                                             {'name': 'ASSISTANTS_BOT_USERS', 'value': 'off'}])

    def test_each_volume_has_one_writer(self):
        _, c = containers(render())
        mounts = {n: {m['name']: m.get('readOnly', False) for m in c[n]['volumeMounts']} for n in c}
        self.assertIs(mounts['server']['home'], True)
        self.assertIs(mounts['server']['config'], False)
        self.assertIs(mounts['agent']['home'], False)
        self.assertIs(mounts['agent']['config'], True)

    def test_agent_has_private_scratch_and_no_writable_shared_temp(self):
        pod, c = containers(render())
        agent_mounts = {m['mountPath']: m for m in c['agent']['volumeMounts']}
        volume = agent_mounts['/run/assistants-scratch']['name']
        self.assertNotIn(volume, {m['name'] for m in c['server']['volumeMounts']})
        for path in ('/tmp', '/var/tmp', '/dev/shm'):
            mount = agent_mounts[path]
            self.assertIs(mount['readOnly'], True)
            self.assertNotEqual(mount['name'], volume)
            self.assertEqual(next(v for v in pod['volumes'] if v['name'] == mount['name'])['emptyDir'], {})

    def test_network_policy_blocks_private_ranges(self):
        policy = render()['NetworkPolicy']['spec']
        self.assertEqual(policy['policyTypes'], ['Ingress', 'Egress'])
        blocks = [t['ipBlock'] for rule in policy['egress'] for t in rule['to'] if 'ipBlock' in t]
        v4 = [b for b in blocks if b['cidr'] == '0.0.0.0/0'][0]
        for cidr in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16'):
            self.assertIn(cidr, v4['except'])
        v6 = [b for b in blocks if b['cidr'] == '::/0'][0]
        for cidr in ('fc00::/7', 'fe80::/10', '64:ff9b::/96'):  # the last: NAT64 of the IPv4 ranges
            self.assertIn(cidr, v6['except'])
        self.assertEqual(policy['ingress'][0]['ports'], [{'protocol': 'TCP', 'port': 8080}])

    def test_only_the_server_gets_the_password(self):
        containers = {c['name']: c for c in render()['Deployment']['spec']['template']['spec']['containers']}
        env = {e['name']: e for e in containers['server']['env']}
        self.assertEqual(env['ASSISTANTS_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'password')
        self.assertEqual(env['GOMEMLIMIT']['value'], '400MiB')
        agent_env = [e['name'] for e in containers['agent'].get('env', [])]
        self.assertFalse([n for n in agent_env if 'PASSWORD' in n or 'TOKEN' in n or 'KEY' in n], agent_env)

    def test_extra_blocked_cidrs_by_family(self):
        policy = render('networkPolicy.blockedCIDRs[0]=203.0.113.0/24',
                        'networkPolicy.blockedCIDRs[1]=2001:db8::/32')['NetworkPolicy']['spec']
        blocks = {t['ipBlock']['cidr']: t['ipBlock']['except']
                  for rule in policy['egress'] for t in rule['to'] if 'ipBlock' in t}
        self.assertIn('203.0.113.0/24', blocks['0.0.0.0/0'])
        self.assertIn('2001:db8::/32', blocks['::/0'])
        self.assertNotIn('2001:db8::/32', blocks['0.0.0.0/0'])

    def test_persistence_keeps_claims_and_chowns(self):
        docs = render_all('persistence.enabled=true')
        claims = {d['metadata']['name']: d for d in docs if d['kind'] == 'PersistentVolumeClaim'}
        self.assertEqual(set(claims), {'rel-home', 'rel-config'})
        for claim in claims.values():
            self.assertEqual(claim['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
        pod = [d for d in docs if d['kind'] == 'Deployment'][0]['spec']['template']['spec']
        self.assertEqual(pod['initContainers'][0]['securityContext']['runAsUser'], 0)
        volumes = {v['name']: v for v in pod['volumes']}
        self.assertEqual(volumes['home']['persistentVolumeClaim']['claimName'], 'rel-home')

    def test_existing_claims_and_no_chown(self):
        docs = render_all('persistence.enabled=true', 'persistence.chown=false',
                          'persistence.home.existingClaim=h', 'persistence.config.existingClaim=c')
        self.assertFalse([d for d in docs if d['kind'] == 'PersistentVolumeClaim'])
        pod = [d for d in docs if d['kind'] == 'Deployment'][0]['spec']['template']['spec']
        self.assertNotIn('initContainers', pod)
        volumes = {v['name']: v for v in pod['volumes']}
        self.assertEqual(volumes['config']['persistentVolumeClaim']['claimName'], 'c')

    def test_ingress_with_basic_auth(self):
        docs = render('ingress.enabled=true', 'ingress.hosts[0]=a.example.org',
                      'traefik.basicAuth.enabled=true', 'traefik.basicAuth.existingSecret=auth')
        self.assertEqual(docs['Middleware']['spec']['basicAuth']['secret'], 'auth')
        notes = docs['Ingress']['metadata']['annotations']
        self.assertEqual(notes['traefik.ingress.kubernetes.io/router.middlewares'],
                         'ns-rel-basic-auth@kubernetescrd')

    def test_extra_init_containers_come_first(self):
        docs = render_all('persistence.enabled=true', 'extraInitContainers[0].name=check',
                          'extraInitContainers[0].image=busybox')
        pod = [d for d in docs if d['kind'] == 'Deployment'][0]['spec']['template']['spec']
        self.assertEqual([c['name'] for c in pod['initContainers']], ['check', 'chown'])
        pod, _ = containers(render('extraInitContainers[0].name=check', 'extraInitContainers[0].image=busybox'))
        self.assertEqual([c['name'] for c in pod['initContainers']], ['check'])

    def test_liveness_probe_is_optional(self):
        _, c = containers(render())
        self.assertNotIn('livenessProbe', c['agent'])
        _, c = containers(render('livenessProbe.agent.exec.command[0]=ls'))
        self.assertEqual(c['agent']['livenessProbe']['exec']['command'], ['ls'])

    def test_device_proxy_by_name(self):
        # Unset, no proxy is believed; set, only the server hears of it.
        _, c = containers(render())
        self.assertNotIn('DEVICE_PROXY', yaml.safe_dump(c['server']['env']))
        _, c = containers(render('deviceProxyHost=pods.ingress.svc.cluster.local.'))
        env = {e['name']: e.get('value') for e in c['server']['env']}
        self.assertEqual(env['ASSISTANTS_DEVICE_PROXY_HOST'], 'pods.ingress.svc.cluster.local.')
        self.assertNotIn('DEVICE_PROXY', yaml.safe_dump(c['agent']))

    def test_cost_cap_and_shares(self):
        def env(*sets):
            _, c = containers(render(*sets))
            return {e['name']: e.get('value') for e in c['server']['env']}, c['agent']
        # By default: a daily cost cap, shares on, no public address.
        server, agent = env()
        self.assertEqual(server['ASSISTANTS_MAX_COST_USD'], '5')
        self.assertNotIn('ASSISTANTS_SHARES', server)
        self.assertNotIn('ASSISTANTS_PUBLIC_URL', server)
        server, agent = env('limits.maxCostUSD=0.5', 'shares.enabled=false',
                            'shares.publicURL=https://assistants.example.org')
        self.assertEqual(server['ASSISTANTS_MAX_COST_USD'], '0.5')
        self.assertEqual(server['ASSISTANTS_SHARES'], 'off')
        self.assertEqual(server['ASSISTANTS_PUBLIC_URL'], 'https://assistants.example.org')
        # None of it is the agent container's business.
        self.assertNotIn('ASSISTANTS_', yaml.safe_dump(agent.get('env', [])))

    def test_images_schedules_and_research(self):
        def env(*sets):
            _, c = containers(render(*sets))
            return {e['name']: e.get('value') for e in c['server']['env']}, c['agent']
        # By default: pictures with the built-in model and a daily cap,
        # schedules in UTC, 25 sources for deep research.
        server, agent = env()
        self.assertEqual(server['ASSISTANTS_IMAGE_MODEL'], 'google/gemini-3.1-flash-lite-image')
        self.assertEqual(server['ASSISTANTS_MAX_IMAGES'], '20')
        self.assertEqual(server['ASSISTANTS_SCHEDULE_TIMEOUT_MINUTES'], '15')
        self.assertEqual(server['ASSISTANTS_RESEARCH_SOURCES'], '25')
        self.assertNotIn('ASSISTANTS_TZ', server)
        # An empty model switches pictures off (the server reads an
        # unset variable as its default, so "off" is said).
        server, agent = env('images.model=', 'images.maxPerDay=3', 'timezone=Europe/Sofia',
                            'schedules.timeoutMinutes=5', 'research.maxSources=6')
        self.assertEqual(server['ASSISTANTS_IMAGE_MODEL'], 'off')
        self.assertEqual(server['ASSISTANTS_MAX_IMAGES'], '3')
        self.assertEqual(server['ASSISTANTS_TZ'], 'Europe/Sofia')
        self.assertEqual(server['ASSISTANTS_SCHEDULE_TIMEOUT_MINUTES'], '5')
        self.assertEqual(server['ASSISTANTS_RESEARCH_SOURCES'], '6')
        # The agent container gets the zone for the bots' clock, and
        # none of the server's settings: what a bot is offered reaches
        # it through the runner, per pi process.
        self.assertEqual(agent['env'], [{'name': 'TZ', 'value': 'Europe/Sofia'}])

    def test_temporary_chats_get_a_memory_scratch(self):
        pod, c = containers(render())
        volumes = {v['name']: v for v in pod['volumes']}
        # Memory, bounded: nothing of a temporary chat on a node's disk.
        self.assertEqual(volumes['temp']['emptyDir'], {'medium': 'Memory', 'sizeLimit': '512Mi'})
        mounts = {n: {m['name']: m for m in c[n]['volumeMounts']} for n in c}
        # One writer, as for every volume: the agent side; the server reads.
        self.assertEqual(mounts['agent']['temp'], {'name': 'temp', 'mountPath': '/run/assistants-temp'})
        self.assertIs(mounts['server']['temp']['readOnly'], True)
        self.assertEqual(mounts['server']['temp']['mountPath'], '/run/assistants-temp')
        env = {e['name']: e.get('value') for e in c['server']['env']}
        self.assertEqual(env['ASSISTANTS_TEMP_TTL_MINUTES'], '60')
        self.assertEqual(env['ASSISTANTS_TEMP_MAX_CHATS'], '5')
        pod, c = containers(render('temporary.enabled=false', 'temporary.ttlMinutes=15'))
        self.assertNotIn('temp', {v['name'] for v in pod['volumes']})
        for name in ('server', 'agent'):
            self.assertNotIn('temp', {m['name'] for m in c[name]['volumeMounts']})
        env = {e['name']: e.get('value') for e in c['server']['env']}
        self.assertEqual(env['ASSISTANTS_TEMP_TTL_MINUTES'], '15')

    def test_no_browser_by_default(self):
        docs = render_all()
        self.assertEqual([d['kind'] for d in docs].count('Deployment'), 1)
        self.assertNotIn('browser', yaml.safe_dump(docs).lower().replace('browser-token', ''))
        _, c = containers(render())
        env = {e['name'] for e in c['server']['env']}
        self.assertNotIn('ASSISTANTS_BROWSER_URL', env)
        self.assertIn('ASSISTANTS_VAULT_KEY', env)

    def browser(self, *sets):
        """The rendered documents with the browser, by kind and name."""
        docs = render_all('browser.enabled=true', *sets)
        return {(d['kind'], d['metadata']['name']): d for d in docs}

    def test_browser_pod_is_locked_down(self):
        docs = self.browser()
        pod = docs['Deployment', 'rel-browser']['spec']['template']['spec']
        self.assertIs(pod['automountServiceAccountToken'], False)
        self.assertEqual(pod['securityContext']['seccompProfile'],
                         {'type': 'Localhost', 'localhostProfile': 'profiles/assistants-browser.json'})
        (c,) = pod['containers']
        ctx = c['securityContext']
        self.assertEqual(ctx['runAsUser'], 0)
        self.assertEqual(ctx['runAsGroup'], 0)
        self.assertIs(ctx['allowPrivilegeEscalation'], False)
        self.assertIs(ctx['readOnlyRootFilesystem'], True)
        self.assertEqual(ctx['capabilities'],
                         {'drop': ['ALL'], 'add': ['SETUID', 'SETGID', 'CHOWN', 'DAC_OVERRIDE', 'KILL']})
        # One Chromium per bot: the daemon's caps (docs/browserd.md) are
        # measured against this limit.
        self.assertEqual(c['resources']['limits']['memory'], '2Gi')
        self.assertEqual(c['resources']['requests']['memory'], '256Mi')
        # Nothing of the bots or the server is mounted: scratch only.
        self.assertEqual({v['name'] for v in pod['volumes']}, {'scratch', 'shm'})
        self.assertTrue(all('emptyDir' in v for v in pod['volumes']))
        # The Service and the pod's labels are the browser's own: the
        # server's Service must not select this pod, nor the other way.
        labels = docs['Deployment', 'rel-browser']['spec']['template']['metadata']['labels']
        self.assertEqual(docs['Service', 'rel-browser']['spec']['selector'], labels)
        self.assertNotEqual(docs['Service', 'rel']['spec']['selector'], labels)
        self.assertFalse(docs['Service', 'rel']['spec']['selector'].items() <= labels.items())

    def test_browser_token_reaches_two_containers_only(self):
        docs = self.browser()
        _, c = containers({'Deployment': docs['Deployment', 'rel']})
        server = {e['name']: e for e in c['server']['env']}
        self.assertEqual(server['ASSISTANTS_BROWSER_URL']['value'], 'http://rel-browser:8090')
        ref = {'secretKeyRef': {'name': 'keys', 'key': 'browser-token'}}
        self.assertEqual(server['ASSISTANTS_BROWSER_TOKEN']['valueFrom'], ref)
        (b,) = docs['Deployment', 'rel-browser']['spec']['template']['spec']['containers']
        env = {e['name']: e for e in b['env']}
        self.assertEqual(env['ASSISTANTS_BROWSER_TOKEN']['valueFrom'], ref)
        # The browser pod has that one key and nothing else of the Secret.
        self.assertEqual(yaml.safe_dump(b).count('secretKeyRef'), 1)
        self.assertNotIn('envFrom', b)
        # The agent container: no Secret, and not a word of the browser.
        agent = yaml.safe_dump(c['agent'])
        self.assertNotIn('secretKeyRef', agent)
        self.assertNotIn('BROWSER', agent)
        self.assertNotIn('VAULT', agent)

    def test_browser_allow_hosts_is_never_rendered(self):
        # The development switch that lifts the address rules: absent
        # from every rendered manifest, and refused when asked for.
        for sets in ((), ('browser.seccomp=unconfined',), ('browser.env[0].name=ASSISTANTS_BROWSER_MAX_CONTEXTS',
                                                         'browser.env[0].value=2')):
            self.assertNotIn('ASSISTANTS_BROWSER_ALLOW_HOSTS', yaml.safe_dump(render_all('browser.enabled=true', *sets)))
        with self.assertRaises(subprocess.CalledProcessError):
            render_all('browser.enabled=true', 'browser.env[0].name=ASSISTANTS_BROWSER_ALLOW_HOSTS',
                       'browser.env[0].value=10.0.0.1:80')

    def test_browser_seccomp_modes(self):
        def pod(mode):
            spec = self.browser('browser.seccomp=' + mode)['Deployment', 'rel-browser']['spec']['template']['spec']
            return spec['securityContext']['seccompProfile'], {e['name'] for e in spec['containers'][0]['env']}
        profile, env = pod('unconfined')
        self.assertEqual(profile, {'type': 'Unconfined'})
        self.assertNotIn('ASSISTANTS_BROWSER_NO_SANDBOX', env)
        profile, env = pod('runtimeDefault-nosandbox')
        self.assertEqual(profile, {'type': 'RuntimeDefault'})
        self.assertIn('ASSISTANTS_BROWSER_NO_SANDBOX', env)
        _, env = pod('localhost')
        self.assertNotIn('ASSISTANTS_BROWSER_NO_SANDBOX', env)
        with self.assertRaises(subprocess.CalledProcessError):
            render_all('browser.enabled=true', 'browser.seccomp=off')

    def test_browser_network_policy(self):
        docs = self.browser()
        policy = docs['NetworkPolicy', 'rel-browser']['spec']
        self.assertEqual(policy['policyTypes'], ['Ingress', 'Egress'])
        self.assertEqual(policy['podSelector']['matchLabels']['app.kubernetes.io/name'], 'assistants-browser')
        # In: from the server's pod only, on the daemon's port only.
        (rule,) = policy['ingress']
        self.assertEqual(rule['ports'], [{'protocol': 'TCP', 'port': 8090}])
        self.assertEqual(rule['from'], [{'podSelector': {'matchLabels': {
            'app.kubernetes.io/name': 'assistants', 'app.kubernetes.io/instance': 'rel'}}}])
        # Out: DNS and the internet, without the private ranges.
        blocks = [t['ipBlock'] for r in policy['egress'] for t in r['to'] if 'ipBlock' in t]
        v4 = [b for b in blocks if b['cidr'] == '0.0.0.0/0'][0]
        for cidr in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', '127.0.0.0/8'):
            self.assertIn(cidr, v4['except'])
        self.assertFalse([t for r in policy['egress'] for t in r['to'] if 'podSelector' in t and 'namespaceSelector' not in t])
        # The server's pod may reach the browser pod, and only its port.
        server = docs['NetworkPolicy', 'rel']['spec']['egress']
        to = [r for r in server if any(t.get('podSelector', {}).get('matchLabels', {}).get('app.kubernetes.io/name') ==
                                       'assistants-browser' for t in r['to'])]
        self.assertEqual(len(to), 1)
        self.assertEqual(to[0]['ports'], [{'protocol': 'TCP', 'port': 8090}])
        # Without the browser the server's pod has no such door.
        plain = render()['NetworkPolicy']['spec']['egress']
        self.assertFalse([r for r in plain for t in r['to'] if 'podSelector' in t and 'namespaceSelector' not in t])

    def test_digest_wins_over_tag(self):
        _, c = containers(render('image.digest=sha256:abc'))
        self.assertEqual(c['server']['image'], 'assistants@sha256:abc')
        self.assertEqual(c['agent']['image'], 'assistants@sha256:abc')


if __name__ == '__main__':
    unittest.main()
