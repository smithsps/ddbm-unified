import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { KV, KvKeyArea } from "../../db.ts";
import { Transaction } from "../../models/tokens.ts";
import { format } from "jsr:@std/datetime";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("list").setDescription(
      "List recent token transactions.",
    ).addUserOption((option) =>
      option.setName("user").setDescription(
        "The user receieving the token.",
      ).setRequired(false)
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const target_user = interaction.options.getUser("user");

    let iter;
    if (target_user) {
      iter = await KV.list<Transaction>({
        prefix: [KvKeyArea.TRANSACTIONS, target_user.id],
      });
    } else {
      iter = await KV.list<Transaction>({
        prefix: [KvKeyArea.TRANSACTIONS],
      });
    }

    let transactions: Transaction[] = [];
    for await (const { value } of iter) {
      transactions.push(value);
    }

    transactions.sort((a, b) => Number(b.createdAt) - Number(a.createdAt));

    transactions = transactions.splice(0, 20);

    let results = "Tokens Log:";

    if (!transactions) {
      results += "\nNo transactions found for user.";
    } else {
      for (const t of transactions) {
        const date = format(new Date(t.createdAt), "yyyy/MM/dd hh:mm:ss a");
        results +=
          `\n[${date}] <@${t.sender_user_id}> =>  ${t.amount} ${t.token} => <@${t.user_id}>`;
      }
    }

    await interaction.reply({
      content: results,
      ephemeral: true,
    });
  },
};
