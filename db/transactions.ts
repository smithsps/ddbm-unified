import { Result, wrap } from "../models/result.ts";
import { TokenUserTotal, Transaction } from "../models/tokens.ts";
import { DB } from "./db.ts";

export class DbTransactions {
  public static AddTransaction(t: Transaction): Result<number> {
    return wrap(() =>
      DB.exec(
        "INSERT INTO transactions VALUES (:id, :user_id, :sender_user_id, :token, :amount, :source, :createdAt);",
        {
          id: t.id,
          user_id: t.user_id,
          sender_user_id: t.sender_user_id,
          token: t.token,
          amount: t.amount,
          source: t.source,
          createdAt: t.createdAt,
        },
      )
    );
  }

  public static GetTransactionsByUser(user_id: string): Result<Transaction[]> {
    return wrap(() =>
      DB.prepare(
        `
          SELECT id, user_id, sender_user_id, token, amount, source, createdAt
          FROM transactions
          WHERE user_id = ?
        `,
      ).all<Transaction>(user_id)
    );
  }

  public static GetTransactionsSentByUserTokenDate(
    user_id: string,
    token: string,
    datetime: number,
  ): Result<Transaction[]> {
    return wrap(() =>
      DB.prepare(
        `
          SELECT id, user_id, sender_user_id, token, amount, source, createdAt
          FROM transactions
          WHERE sender_user_id = ? AND token = ? AND createdAt > ?
        `,
      ).all<Transaction>(user_id, token, datetime)
    );
  }

  public static GetTokenTotals(token: string): Result<TokenUserTotal[]> {
    return wrap(() =>
      DB.prepare(
        `
          SELECT token, user_id, SUM(amount) as total
          FROM transactions
          WHERE token = ?
          GROUP BY token, user_id
          ORDER BY SUM(amount) desc
        `,
      ).all<TokenUserTotal>(token)
    );
  }
}

// // Transfer all records to SQLITE
// const iter = KV.list<Transaction>({
//   prefix: ["transactions"],
// });

// const transactions: Transaction[] = [];
// for await (const { value } of iter) {
//   transactions.push(value);
// }

// try {
//   for (const t of transactions) {
//     DbTransactions.AddTransaction(t);
//   }
// } catch (e) {
//   console.log("Failed to transfer KV to SQLite", e);
// }

// LOG().info(`Added ${transactions.length} transactions to SQL.`);
