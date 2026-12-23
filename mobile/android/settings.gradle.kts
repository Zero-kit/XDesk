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
        if (System.getenv("GITHUB_ACTIONS") == "true" && System.getenv("XDESK_SKIP_CENTRAL_MIRROR") != "true") {
            maven("https://maven-central.storage-download.googleapis.com/maven2/") {
                content {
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
