/**
 * Everything that differs between the documentation sites of the organisation.
 *
 * The values of Rookery. The rest of the site follows the docs base
 * (https://github.com/aiviarium/docs-base), which reads them from here.
 */

export interface NavLink {
  text: string;
  url: string;
  /** Opens outside the site. Links that start with http are external anyway. */
  external?: boolean;
}

export interface Feature {
  title: string;
  description: string;
  url?: string;
}

/** One image in a dark and a light version, as paths under public/. */
export interface Themed {
  dark: string;
  light: string;
}

export interface DocsConfig {
  /** The name in title case, as it appears in prose: "Rookery". */
  name: string;
  /** The lowercase name used in URLs, packages and commands: "rookery". */
  slug: string;
  /** One sentence, shown under the wordmark and in the page metadata. */
  description: string;
  /** The area after "Aiviarium /" in the small label above the wordmark. */
  area: string;
  /** The project colour. `light` is the darker tone that passes 4.5:1 on white. */
  colour: Themed;
  /** The repository, linked from the header and the "Edit on GitHub" links. */
  repo: string;
  /** The folder of the docs inside the repository, for "Edit on GitHub". */
  repoDocsPath: string;
  /**
   * The badge beside the name in the header, such as the version. Drawn like the
   * organisation's badges: the label on a dark field, the value on the project
   * colour. Leave it out to hide it.
   */
  chip?: { label: string; value: string };
  /**
   * Badges from the organisation's badge endpoint, shown on the landing page and
   * in the README.
   */
  badges: {
    /** The badge endpoint. */
    host: string;
    /** The file name of a GitHub Actions workflow, for a CI badge. */
    ci?: string;
    /** Show the latest GitHub release. */
    release?: boolean;
  };
  install: {
    label: string;
    command: string;
  };
  /** The two buttons under the description. The first one is outlined in the project colour. */
  actions: [NavLink, NavLink];
  assets: {
    /** The detailed icon, shown at 128 px on the landing page. */
    icon: Themed;
    /** The `-icon` file, drawn for 24 to 48 px, used in the header lockup. */
    navIcon: Themed;
    /** The `-16` file, drawn on the pixel grid for 16 px: the favicon. */
    favicon: Themed;
    /** The faceted wordmark, for word sizes of 24 px and above. */
    wordmark: Themed;
    /** The plain wordmark in `currentColor` (`-mono`), for the 18 px header lockup. */
    wordmarkSolid: string;
  };
  /** Links in the header, after the name. */
  nav: NavLink[];
  /** Cards on the landing page. Leave the list empty to hide them. */
  features: Feature[];
}

const config: DocsConfig = {
  name: 'Rookery',
  slug: 'rookery',
  description: 'Hosts, machines and plugins for coding agents, on a Sparrow hub over a Nebula mesh.',
  area: 'Development machines',
  colour: { dark: '#F2B33D', light: '#9A6200' },
  repo: 'https://github.com/aiviarium/rookery',
  repoDocsPath: 'docs/content/docs',
  badges: {
    host: 'https://aiviarium-badges.helight.workers.dev',
    ci: 'ci.yml',
    release: true,
  },
  install: {
    label: 'Install the client on Linux or macOS',
    command: 'curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sh',
  },
  actions: [
    { text: 'Get started', url: '/docs/start/quick-start' },
    { text: 'Read the docs', url: '/docs' },
  ],
  assets: {
    icon: { dark: '/brand/rookery.svg', light: '/brand/rookery-light.svg' },
    navIcon: { dark: '/brand/rookery-icon.svg', light: '/brand/rookery-icon-light.svg' },
    favicon: { dark: '/brand/rookery-16.svg', light: '/brand/rookery-16-light.svg' },
    wordmark: {
      dark: '/brand/rookery-wordmark.svg',
      light: '/brand/rookery-wordmark-light.svg',
    },
    wordmarkSolid: '/brand/rookery-wordmark-mono.svg',
  },
  nav: [
    { text: 'Guide', url: '/docs' },
    { text: 'CLI', url: '/docs/reference/cli' },
  ],
  features: [
    {
      title: 'One command installs a server',
      description:
        'The hub, Rookery, Postgres, Zitadel and the mesh, on one Ubuntu machine. Running it again changes only what is missing.',
      url: '/docs/use/server',
    },
    {
      title: 'A mesh it runs itself',
      description: 'Rookery is the Nebula CA. Hosts and people join with one-time invites and renew their own certificates.',
      url: '/docs/use/mesh',
    },
    {
      title: 'Hosts without SSH',
      description: 'rookeryd dials in to the hub. Terminals, files, units and logs go through it, after one enrolment.',
      url: '/docs/use/hosts',
    },
    {
      title: 'Profiles applied on the host',
      description: 'Rookery sends a bundle of the role and the features. Ansible runs locally on the host and streams its log back.',
      url: '/docs/use/profiles',
    },
    {
      title: 'Machines from Incus and Docker',
      description: 'A node makes containers and VMs through the engine, and each one joins as a host and is applied.',
      url: '/docs/use/machines',
    },
    {
      title: 'Plugins from folders and git',
      description: 'Sources pinned by commit. Host features, host halves on Bun and client halves as signed web modules.',
      url: '/docs/extend',
    },
  ],
};

export default config;
