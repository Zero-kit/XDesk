pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        if (System.getenv("GITHUB_ACTIONS") == "true") {
            exclusiveContent {
                forRepository {
                    maven("https://maven-central.storage-download.googleapis.com/maven2/")
                }
                filter {
                    includeGroup("junit")
                    includeGroup("org.hamcrest")
                }
            }
        }
        mavenCentral()
    }
}

rootProject.name = "XDeskAndroid"
include(":app")
