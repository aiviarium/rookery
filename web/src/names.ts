// Generated names for new hosts and machines, such as swift-otter.

const ADJECTIVES = (
  "amber brave bright calm clever cosy crisp eager fancy gentle glad golden happy jolly keen kind lively lucky merry mellow " +
  "misty nimble noble plucky proud quick quiet rapid rosy shy silver sleek snowy steady sunny swift tidy witty young zesty"
).split(" ")

const NOUNS = (
  "badger beaver bison crane crow deer dove eagle falcon ferret finch fox gecko goose hare hawk heron ibis koala lark " +
  "lemur lynx marten mole moose newt otter owl panda puffin quail raven robin seal sparrow stoat swan tern walrus wren"
).split(" ")

const pick = <T>(l: readonly T[], rand: () => number): T => l[Math.floor(rand() * l.length) % l.length]!

/** An adjective-noun name not in taken. After a few clashes it gets a number. */
export function newHostName(taken: Iterable<string> = [], rand: () => number = Math.random): string {
  const used = new Set([...taken].map((x) => x.toLowerCase()))
  for (let i = 0; i < 20; i++) {
    const n = `${pick(ADJECTIVES, rand)}-${pick(NOUNS, rand)}`
    if (!used.has(n)) return n
  }
  const base = `${pick(ADJECTIVES, rand)}-${pick(NOUNS, rand)}`
  for (let i = 2; ; i++) if (!used.has(`${base}-${i}`)) return `${base}-${i}`
}
