import { Database } from "jsr:@db/sqlite@0.12";

// export const KV = await Deno.openKv("./bot.db");
export const DB = new Database("./bot.db", { int64: true });

// export enum KvKeyArea {
//   TRANSACTIONS = "transactions",
//   RATELIMIT = "ratelimits",
// }

DB.exec(`
  CREATE TABLE IF NOT EXISTS transactions (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL,
    sender_user_id TEXT,
    token TEXT,
    amount NUMERIC NOT NULL,
    source TEXT,
    createdAt INTEGER
  );

  CREATE TABLE IF NOT EXISTS sanctions (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL,
    sender_user_id TEXT,
    type TEXT,
    source TEXT,
    days INTEGER,
    createdAt INTEGER,
    endsAt INTEGER
  );
`);
