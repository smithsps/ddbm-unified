import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { Transaction } from "../../models/tokens.ts";
import { format } from "jsr:@std/datetime";
import { DbTransactions } from "../../db/transactions.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("list").setDescription(
      "List recent token transactions.",
    ).addUserOption((option) =>
      option.setName("user").setDescription(
        "The user receieving the token.",
      ).setRequired(true)
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const target_user = interaction.options.getUser("user");

    if (!target_user) {
      await interaction.reply({
        content: "There was an unexpected error.",
        ephemeral: true,
      });

      return;
    }

    const result = DbTransactions.GetTransactionsByUser(target_user.id);

    if (!result.ok) {
      await interaction.reply({
        content: "There was an unexpected error.",
        ephemeral: true,
      });

      return;
    }

    let transactions: Transaction[] = result.value;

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
