"""Render checks for deploy/helm/assistants (needs helm and PyYAML)."""
import subprocess
import unittest
from pathlib import Path

import yaml

CHART = Path(__file__).resolve().parent.parent / 'deploy' / 'helm' / 'assistants'


def render_all(*sets, secret=True):
    """Every rendered document, in order."""
    args = ['helm', 'template', 'rel', str(CHART), '--namespace', 'ns']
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

    def test_two_uids_and_no_privileges(self):
        _, c = containers(render())
        self.assertEqual(c['server']['securityContext']['runAsUser'], 1001)
        self.assertEqual(c['agent']['securityContext']['runAsUser'], 1000)
        for name in ('server', 'agent'):
            ctx = c[name]['securityContext']
            self.assertIs(ctx['allowPrivilegeEscalation'], False)
            self.assertIs(ctx['runAsNonRoot'], True)
            self.assertEqual(ctx['capabilities'], {'drop': ['ALL']})

    def test_each_volume_has_one_writer(self):
        _, c = containers(render())
        mounts = {n: {m['name']: m.get('readOnly', False) for m in c[n]['volumeMounts']} for n in c}
        self.assertIs(mounts['server']['home'], True)
        self.assertIs(mounts['server']['config'], False)
        self.assertIs(mounts['agent']['home'], False)
        self.assertIs(mounts['agent']['config'], True)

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

    def test_digest_wins_over_tag(self):
        _, c = containers(render('image.digest=sha256:abc'))
        self.assertEqual(c['server']['image'], 'assistants@sha256:abc')
        self.assertEqual(c['agent']['image'], 'assistants@sha256:abc')


if __name__ == '__main__':
    unittest.main()
