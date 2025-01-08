import { Client, Events, GatewayIntentBits } from "discord.js";
import { setupCommands } from "./commands/commands.ts";
import { checkConfig, CONFIG } from "./config.ts";
import { sleepAndDeleteReply } from "./commands/helper/helper.ts";
import { deletePidFile, writePidFile } from "./pid.ts";
import { LOG, setupLogger } from "./logger.ts";
import { DB } from "./db/db.ts";

checkConfig();
setupLogger();

const client = new Client({ intents: [GatewayIntentBits.Guilds] });

setupCommands(client);

client.once(Events.ClientReady, (readyClient) => {
  LOG().info(`Ready! Logged in as ${readyClient.user.tag}`);
});

client.on(Events.InteractionCreate, async (interaction) => {
  if (!interaction.isChatInputCommand()) return;

  const command = interaction.client.commands.get(interaction.commandName);

  if (!command) {
    console.error(`No command matching ${interaction.commandName} was found.`);
    return;
  }

  try {
    await command.execute(interaction);
  } catch (error) {
    console.error(error);
    if (interaction.replied || interaction.deferred) {
      await interaction.followUp({
        content: "There was an error while executing this command!",
        ephemeral: true,
      });
    } else {
      await interaction.reply({
        content: "There was an error while executing this command!",
        ephemeral: true,
      });
    }

    await sleepAndDeleteReply(interaction, 3000);
  }
});

await client.login(CONFIG.TOKEN);

writePidFile();
Deno.addSignalListener("SIGINT", () => {
  deletePidFile();
  DB.close();
  Deno.exit();
});
