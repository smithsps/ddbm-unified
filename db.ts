export const KV = await Deno.openKv("./bot.db");

export enum KvKeyArea {
  TRANSACTIONS = "transactions",
  RATELIMIT = "ratelimits",
}
