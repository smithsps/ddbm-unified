import {
  ChatInputCommandInteraction,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { TOKENS } from "./tokens.ts";
import { KV } from "../../db.ts";
import { Transaction } from "../../models/tokens.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("check").setDescription(
      "Check how many tokens you have.",
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const iter = await KV.list<Transaction>({
      prefix: ["transactions", interaction.user.id],
    });

    const transactions: Transaction[] = [];
    for await (const { value } of iter) {
      transactions.push(value);
    }

    let results = "Tokens:";
    let amount = 0;
    for (const token of TOKENS) {
      amount = 0;
      for (const transaction of transactions) {
        if (transaction.token == token.id) {
          amount += transaction.amount;
        }
      }

      results += `\nYou have ${amount} ${token.name}.`;
    }

    await interaction.reply({
      content: results,
      ephemeral: true,
    });

    await sleepAndDeleteReply(interaction, 5000);
  },
};
