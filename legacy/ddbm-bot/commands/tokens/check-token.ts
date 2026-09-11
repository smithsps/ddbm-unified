import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { TOKENS } from "./tokens.ts";
import { Token } from "../../models/tokens.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";
import { DbTransactions } from "../../db/transactions.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("check").setDescription(
      "Check how many tokens you have.",
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const getTransactions = DbTransactions.GetTransactionsByUser(
      interaction.user.id,
    );

    if (!getTransactions.ok) {
      await interaction.reply({
        content: "There was an unexpected error.",
        ephemeral: true,
      });

      await sleepAndDeleteReply(interaction, 2000);

      return;
    }

    const transactions = getTransactions.value;

    const pluralize = (token: Token): string => {
      if (amount == 1) return token.name;
      return token.plural;
    };

    let results = "";
    let amount = 0;
    for (const token of TOKENS) {
      amount = 0;
      for (const transaction of transactions) {
        if (transaction.token == token.id) {
          amount += transaction.amount;
        }
      }

      results += `\nYou have ${amount} ${pluralize(token)}.`;
    }

    await interaction.reply({
      content: results,
      ephemeral: true,
    });

    await sleepAndDeleteReply(interaction, 10000);
  },
};
